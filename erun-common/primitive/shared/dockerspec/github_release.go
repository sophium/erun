package dockerspec

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/go-github/v74/github"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/infra/gitx"
	"github.com/sophium/erun/erun-common/infra/registry"
)

// Leave host aliases, account selection and ambiguous remotes to gh.
func releaseClient(dir string) (*github.Client, string, string, bool) {
	token, ok := registry.GitHubToken("")
	if !ok || token == "" || os.Getenv("GH_HOST") != "" && os.Getenv("GH_HOST") != "github.com" {
		return nil, "", "", false
	}
	owner, repo, ok := gitx.GitHubRepository(dir)
	if !ok {
		return nil, "", "", false
	}
	return github.NewClient(nil).WithAuthToken(token), owner, repo, true
}

func uploadReleaseAssets(trace core.Context, client *github.Client, owner, repo string, spec model.ReleaseSpec, files []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	tag := "v" + spec.Version
	if err := validateReleaseFiles(files); err != nil {
		return err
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
		release, err = createDraft(ctx, api, owner, repo, tag, spec)
		if err != nil {
			return err
		}
	} else {
		trace.TraceCommand(spec.ProjectRoot, "gh", githubReleaseUploadArgs(tag, files)...)
	}
	return finishRelease(ctx, trace, api, owner, repo, tag, files, release, create)
}

func uploadFiles(ctx context.Context, api *github.RepositoriesService, owner, repo string, release *github.RepositoryRelease, files []string) error {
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
	return nil
}

func validateReleaseFiles(files []string) error {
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
	return nil
}

func publishDraft(ctx context.Context, trace core.Context, api *github.RepositoriesService, owner, repo string, id int64) error {
	release, _, err := api.EditRelease(ctx, owner, repo, id, &github.RepositoryRelease{Draft: github.Ptr(false)})
	if err != nil {
		return err
	}
	if trace.Stdout != nil {
		_, _ = fmt.Fprintln(trace.Stdout, release.GetHTMLURL())
	}
	return nil
}

func createDraft(ctx context.Context, api *github.RepositoriesService, owner, repo, tag string, spec model.ReleaseSpec) (*github.RepositoryRelease, error) {
	release, _, err := api.CreateRelease(ctx, owner, repo, &github.RepositoryRelease{
		TagName: github.Ptr(tag), Name: github.Ptr("Release " + spec.Version), Draft: github.Ptr(true),
		Prerelease: github.Ptr(strings.Contains(spec.Version, "-rc.") || strings.Contains(spec.Version, "-pr.")), GenerateReleaseNotes: github.Ptr(true),
	})
	return release, err
}

func finishRelease(ctx context.Context, trace core.Context, api *github.RepositoriesService, owner, repo, tag string, files []string, release *github.RepositoryRelease, create bool) error {
	if release.GetID() == 0 {
		return fmt.Errorf("missing GitHub release ID for %s", tag)
	}
	if err := uploadFiles(ctx, api, owner, repo, release, files); err != nil {
		return err
	}
	if create {
		return publishDraft(ctx, trace, api, owner, repo, release.GetID())
	}

	return nil
}
