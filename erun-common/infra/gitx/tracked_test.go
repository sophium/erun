package gitx

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalTrackedCleanMatchesGit(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("test needs Git")
	}
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "empty"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("ERUN_GIT_BIN", "")
	run := func(args ...string) string {
		cmd := exec.Command(git, append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(args, string(out), err)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, value string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q")
	if err := os.Mkdir(filepath.Join(dir, "data"), 0700); err != nil {
		t.Fatal(err)
	}
	write("data/one", "first")
	write("data.txt", "second")
	run("add", ".")
	run("commit", "-qm", "init")
	check := func(name string) {
		want := run("status", "--porcelain", "--untracked-files=no") == ""
		t.Run(name, func(t *testing.T) {
			t.Setenv("PATH", dir)
			if got, ok := LocalTrackedClean(dir); !ok || got != want {
				t.Fatalf("clean=%v handled=%v want %v", got, ok, want)
			}
		})
	}
	check("clean")
	if err := os.Symlink("data/one", filepath.Join(dir, "link")); err == nil {
		run("add", "link")
		run("commit", "-qm", "link")
		check("symlink")
	}
	write("data/.gitattributes", "one text eol=lf\n")
	check("unchanged LF text")
	if err := os.Remove(filepath.Join(dir, "data/.gitattributes")); err != nil {
		t.Fatal(err)
	}
	write("untracked", "ignored by gate")
	check("untracked")
	write("data/one", "other")
	check("modified")
	run("add", "data/one")
	check("staged")
	run("reset", "--hard", "-q")
	run("rm", "-q", "data.txt")
	check("removed")
	run("reset", "--hard", "-q")
	write("data/.gitattributes", "one text\n")
	if _, ok := LocalTrackedClean(dir); ok {
		t.Fatal("did not defer attributes to Git")
	}
}
