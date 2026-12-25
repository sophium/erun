package registry

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGitHubTokenWithoutCLI(t *testing.T) {
	old := readGitHubCredential
	defer func() { readGitHubCredential = old }()
	readGitHubCredential = nil
	dir := t.TempDir()
	for _, key := range []string{"ERUN_GH_BIN", "GH_TOKEN", "GITHUB_TOKEN"} {
		t.Setenv(key, "")
	}
	t.Setenv("GH_CONFIG_DIR", dir)
	t.Setenv("PATH", dir)
	check := func(owner, want string, handled bool) {
		t.Helper()
		got, ok := GitHubToken(owner)
		if got != want || ok != handled {
			t.Errorf("unexpected credential resolution for %q (handled=%v)", owner, ok)
		}
	}
	check("", "", true)
	check("team", "", true)
	if err := os.WriteFile(filepath.Join(dir, "hosts.yml"), []byte(`github.com:
  user: active
  oauth_token: primary
  users:
    team:
      oauth_token: scoped
    other: {}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	check("", "primary", true)
	check("other", "", false)
	check("unknown", "", true)
	readGitHubCredential = func(account string) string {
		if account == "other" {
			return "native"
		}
		return ""
	}
	check("other", "native", true)
	t.Setenv("GH_TOKEN", "environment")
	check("", "environment", true)
	check("TEAM", "scoped", true)
	t.Setenv("ERUN_GH_BIN", "wrapper")
	check("team", "", false)
}
