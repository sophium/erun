package gitx

import (
	"path/filepath"
	"testing"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func TestLocalRevisionWithoutGitBinary(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("ERUN_GIT_BIN", "")
	r, err := git.PlainInit(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	opts := &git.CommitOptions{AllowEmptyCommits: true, Author: &object.Signature{Name: "test", Email: "test@example.com", When: time.Now()}}
	first, err := w.Commit("first", opts)
	if err != nil {
		t.Fatal(err)
	}
	second, err := w.Commit("second", opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Storer.SetReference(plumbing.NewHashReference("refs/remotes/origin/main", first)); err != nil {
		t.Fatal(err)
	}
	assertLocalAhead(t, dir)
	assertGitDir(t, dir)
	for ref, want := range map[string]string{"HEAD": second.String(), "HEAD^": first.String(), "refs/heads/master": second.String()} {
		if got, found, handled := LocalRevision(dir, ref); !handled || !found || got != want {
			t.Errorf("%s = %s, found %t handled %t", ref, got, found, handled)
		}
	}
}

func assertGitDir(t *testing.T, dir string) {
	t.Helper()
	wantPath, err := filepath.EvalSymlinks(filepath.Join(dir, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	if path, ok := LocalGitDir(dir); !ok || path != wantPath {
		t.Fatalf("git dir: %q", path)
	}
}

func assertLocalAhead(t *testing.T, dir string) {
	t.Helper()
	if count, ok := LocalAhead(dir, "origin/main", "HEAD"); !ok || count != 1 {
		t.Fatal(count, ok)
	}
	if count, ok := LocalAhead(dir, "HEAD", "origin/main"); !ok || count != 0 {
		t.Fatal(count, ok)
	}
	if _, ok := LocalAhead(dir, "missing", "HEAD"); ok {
		t.Fatal("missing reference accepted")
	}
}
