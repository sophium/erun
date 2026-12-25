package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-github/v74/github"
)

func TestDesktopRepositoryWithoutTools(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("ERUN_GIT_BIN", "")
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE"} {
		t.Setenv(key, "")
	}
	for _, sub := range []string{"objects", "refs/heads"} {
		if err := os.MkdirAll(filepath.Join(dir, ".git", sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range map[string]string{"HEAD": "ref: refs/heads/feature-2795\n", "refs/heads/feature-2795": "1234567890123456789012345678901234567890\n"} {
		if err := os.WriteFile(filepath.Join(dir, ".git", name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	branch, err := execWorkingIssueCommand(context.Background(), dir, "git", "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil || branch != "feature-2795" {
		t.Fatalf("branch %q: %v", branch, err)
	}
	checkDesktopGitHub(t, dir)
}

func TestDesktopVersionMetadata(t *testing.T) {
	info := stampedCLIInfo("-s -w -X github.com/sophium/erun/cmd/shared.buildVersion=1.2.3 -X=github.com/sophium/erun/cmd/shared.buildCommit=abc -X github.com/sophium/erun/cmd/shared.buildDate=2026-01-02T03:04:05Z")
	if info.Version != "1.2.3" || info.Commit != "abc" || info.Date != "2026-01-02T03:04:05Z" {
		t.Fatal(info)
	}
}

func checkDesktopGitHub(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("GH_REPO", "owner/example")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /repos/owner/example/issues/2795":
			_, _ = fmt.Fprint(w, "{\"title\":\"Example\"}")
		case "GET /repos/sophium/erun/labels":
			_, _ = fmt.Fprint(w, "[{\"name\":\"wip:a\"}]")
		case "POST /repos/sophium/erun/labels":
			w.WriteHeader(http.StatusForbidden)
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := github.NewClient(server.Client())
	client.BaseURL, _ = url.Parse(server.URL + "/")
	for _, tt := range []struct {
		args   []string
		want   string
		denied bool
	}{
		{[]string{"issue", "view", "2795", "--json", "title", "-q", ".title"}, "Example", false},
		{[]string{"label", "list", "--repo", "sophium/erun", "--limit", "100", "--json", "name", "-q", ".[].name"}, "wip:a", false},
		{[]string{"label", "create", "wip:a", "--repo", "sophium/erun", "--color", "FBCA04", "--description", "test"}, "", true},
	} {
		got, handled, err := desktopGitHubQuery(context.Background(), client, dir, tt.args)
		if !handled || got != tt.want || (err != nil) != tt.denied {
			t.Errorf("%v = %q handled %t error %v", tt.args, got, handled, err)
		}
	}
}

func TestUnknownRepositoryNeverInvokesGit(t *testing.T) {
	t.Setenv("ERUN_GIT_BIN", "")
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if _, err := execWorkingIssueCommand(t.Context(), dir, "git", "rev-parse", "--abbrev-ref", "HEAD"); err == nil || !strings.Contains(err.Error(), "ERUN_GIT_BIN") {
		t.Fatalf("unexpected fallback %v", err)
	}
}
