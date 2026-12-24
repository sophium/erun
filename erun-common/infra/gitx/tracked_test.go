package gitx

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sophium/erun/erun-common/base/core"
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
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q")
	if err := os.Mkdir(filepath.Join(dir, "data"), 0o700); err != nil {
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
	checkTrackedEdits(t, dir, run, write, check)
	checkStagedEdits(t, dir, run, write)
	checkUntrackedEdits(t, dir, run, write)

	run("reset", "--hard", "-q")
	run("mv", "data/one", "data/moved")
	if _, ok := localStagedFiles(dir); ok {
		t.Fatal("rename detection must be delegated")
	}
	check("rename")
	run("reset", "--hard", "-q")
	write("data/.gitattributes", "one text\n")
	if _, ok := LocalTrackedClean(dir); ok {
		t.Fatal("did not defer attributes to Git")
	}
}

func checkUntrackedEdits(t *testing.T, dir string, run func(...string) string, write func(string, string)) {
	t.Helper()
	write(".gitignore", "*.tmp\n**/cache/\ndata/**/drop\n/root-only\n")
	write("data/.gitignore", "!keep.tmp\n")
	for _, sub := range []string{"data/cache", "data/deep", "data/deep/cache"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"data/keep.tmp", "data/skip.tmp", "data/cache/secret", "data/deep/drop", "data/deep/cache/test", "root-only", "data/root-only", "data/line\nbreak", "data/one"} {
		write(name, "unstaged")
	}
	if err := os.Remove(filepath.Join(dir, "data.txt")); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{dir, filepath.Join(dir, "data")} {
		var want []string
		for _, args := range [][]string{{"diff", "--relative", "--name-only", "-z"}, {"diff", "--cached", "--relative", "--name-only", "-z"}, {"ls-files", "--others", "--exclude-standard", "-z"}} {
			want = append(want, splitNULSeparatedPaths([]byte(run(append([]string{"-C", root}, args...)...)))...)
		}
		slices.Sort(want)
		want = slices.Compact(want)
		t.Run("working tree", func(t *testing.T) {
			t.Setenv("PATH", dir)
			got, err := GitChangedWorkingTreeFiles(core.StderrOnlyContext(), root)
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("got %q %v want %q", got, err, want)
			}
		})
	}
}

func checkStagedEdits(t *testing.T, dir string, run func(...string) string, write func(string, string)) {
	t.Helper()
	checkStaged := func(root string) {
		t.Helper()
		want := splitNULSeparatedPaths([]byte(run("-C", root, "diff", "--cached", "--relative", "--name-only", "-z")))
		t.Run("staged paths", func(t *testing.T) {
			t.Setenv("PATH", dir)
			got, err := GitStagedFiles(core.StderrOnlyContext(), root)
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("got %q %v want %q", got, err, want)
			}
		})
	}
	checkStaged(dir)
	run("reset", "--hard", "-q")
	write("data/one", "changed")
	write("data/two words", "second")
	write("added", "added")
	run("add", "data", "added")
	checkStaged(dir)
	checkStaged(filepath.Join(dir, "data"))
}

func checkTrackedEdits(t *testing.T, dir string, run func(...string) string, write func(string, string), check func(string)) {
	t.Helper()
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
}
