package gitx

import (
	"os"
	"regexp"
	"strings"
)

var githubRepoName = regexp.MustCompile("^([A-Za-z0-9._-]+)/([A-Za-z0-9._-]+)$")

// GitHubRepository resolves GH_REPO or a single unambiguous GitHub.com origin.
// Leave host aliases and multiple remotes to gh.
func GitHubRepository(dir string) (string, string, bool) {
	name := strings.TrimPrefix(os.Getenv("GH_REPO"), "github.com/")
	if name == "" {
		local, ok := LocalRepository(dir)
		if !ok {
			return "", "", false
		}
		cfg, err := local.Config()
		if err != nil || len(cfg.Remotes) != 1 {
			return "", "", false
		}
		origin := cfg.Remotes["origin"]
		if origin == nil || len(origin.URLs) != 1 {
			return "", "", false
		}
		for _, prefix := range []string{"https://github.com/", "git@github.com:", "ssh://git@github.com/"} {
			if path, ok := strings.CutPrefix(origin.URLs[0], prefix); ok {
				name = strings.TrimSuffix(path, ".git")
				break
			}
		}
	}
	return splitGitHubRepo(name)
}

func splitGitHubRepo(name string) (string, string, bool) {
	m := githubRepoName.FindStringSubmatch(name)
	if len(m) != 3 || m[1] == "." || m[1] == ".." || m[2] == "." || m[2] == ".." {
		return "", "", false
	}
	return m[1], m[2], true
}
