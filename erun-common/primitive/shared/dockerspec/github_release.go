package dockerspec

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/go-github/v74/github"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/infra/gitx"
	"github.com/sophium/erun/erun-common/infra/registry"
)

var releaseRepoName = regexp.MustCompile("^([A-Za-z0-9._-]+)/([A-Za-z0-9._-]+)$")

// Leave host aliases, account selection and ambiguous remotes to gh.
func releaseClient(dir string) (*github.Client, string, string, bool) {
	token, ok := registry.GhcrTokenFromEnv()
	if !ok || core.HasBinaryOverride("gh") || os.Getenv("GH_HOST") != "" && os.Getenv("GH_HOST") != "github.com" {
		return nil, "", "", false
	}
	name := strings.TrimPrefix(os.Getenv("GH_REPO"), "github.com/")
	if name == "" {
		local, ok := gitx.LocalRepository(dir)
		if !ok {
			return nil, "", "", false
		}
		cfg, err := local.Config()
		if err != nil || len(cfg.Remotes) != 1 {
			return nil, "", "", false
		}
		origin := cfg.Remotes["origin"]
		if origin == nil || len(origin.URLs) != 1 {
			return nil, "", "", false
		}
		for _, prefix := range []string{"https://github.com/", "git@github.com:", "ssh://git@github.com/"} {
			if path, ok := strings.CutPrefix(origin.URLs[0], prefix); ok {
				name = strings.TrimSuffix(path, ".git")
				break
			}
		}
	}
	m := releaseRepoName.FindStringSubmatch(name)
	if len(m) != 3 || m[1] == "." || m[1] == ".." || m[2] == "." || m[2] == ".." {
		return nil, "", "", false
	}
	return github.NewClient(nil).WithAuthToken(token), m[1], m[2], true
}

func uploadReleaseAssets(trace core.Context, client *github.Client, owner, repo string, spec model.ReleaseSpec, files []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	tag := "v" + spec.Version
	names := map[string]bool{}
	for _, file := range files {
		name := filepath.Base(file)
		if names[name] {
			return fmt.Errorf("duplicate release asset %s", name)
		}
		names[name] = true
		info, err := os.Stat(file)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("invalid release asset %s", name)
		}
	}
	api := client.Repositories
	release, res, err := api.GetReleaseByTag(ctx, owner, repo, tag)
	create := err != nil && res != nil && res.StatusCode == http.StatusNotFound
	if err != nil && !create {
		return err
	}
	if create {
		trace.TraceCommand(spec.ProjectRoot, "gh", githubReleaseCreateArgs(tag, spec.Version, files)...)
		// A draft prevents publication before every asset has arrived.
		release, _, err = api.CreateRelease(ctx, owner, repo, &github.RepositoryRelease{
			TagName: github.Ptr(tag), Name: github.Ptr("Release " + spec.Version), Draft: github.Ptr(true),
			Prerelease: github.Ptr(strings.Contains(spec.Version, "-rc.") || strings.Contains(spec.Version, "-pr.")), GenerateReleaseNotes: github.Ptr(true)})
		if err != nil {
			return err
		}
	} else {
		trace.TraceCommand(spec.ProjectRoot, "gh", githubReleaseUploadArgs(tag, files)...)
	}
	if release.GetID() == 0 {
		return fmt.Errorf("missing GitHub release ID for %s", tag)
	}
	for _, path := range files {
		name := filepath.Base(path)
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		for _, asset := range release.Assets {
			if asset.GetName() == name {
				if _, err = api.DeleteReleaseAsset(ctx, owner, repo, asset.GetID()); err != nil {
					_ = file.Close()
					return err
				}
				break
			}
		}
		_, _, err = api.UploadReleaseAsset(ctx, owner, repo, release.GetID(), &github.UploadOptions{Name: name, MediaType: "application/vnd.debian.binary-package"}, file)
		_ = file.Close()
		if err != nil {
			return fmt.Errorf("upload %s to release %d: %w", name, release.GetID(), err)
		}
	}
	if create {
		release, _, err = api.EditRelease(ctx, owner, repo, release.GetID(), &github.RepositoryRelease{Draft: github.Ptr(false)})
		if err != nil {
			return err
		}
		if trace.Stdout != nil {
			fmt.Fprintln(trace.Stdout, release.GetHTMLURL())
		}
	}
	return nil
}
