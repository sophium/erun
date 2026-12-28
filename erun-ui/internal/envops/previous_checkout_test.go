package envops

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-ui/internal/uimodel"
)

func TestDirectoryReviewAfterOfflineBranchSwitch(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "empty"))
	t.Setenv("ERUN_GIT_BIN", "")
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if data, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", args, err, data)
		}
	}
	write := func(name string, body string) {
		t.Helper()
		file := filepath.Join(dir, name)
		requireNoError(t, os.MkdirAll(filepath.Dir(file), 0o700), "mkdir")
		requireNoError(t, os.WriteFile(file, []byte(body), 0o600), "write")
	}
	run("init", "-b", "main")
	run("config", "user.name", "Test")
	run("config", "user.email", "test@example.com")
	run("commit", "--allow-empty", "-m", "base")
	run("switch", "-c", "develop")
	write("sub/.gitignore", "build/\n*.tmp\n!keep.tmp\n")
	write("sub/build/tracked", "tracked")
	run("add", "-f", "sub/.gitignore", "sub/build/tracked")
	run("commit", "-m", "ignore outputs")
	write("sub/build/out", "older content")
	write("sub/keep.tmp", "keep")
	run("switch", "main")
	run("commit", "--allow-empty", "-m", "after switch")
	write("sub/build/tracked", "recreated")
	write("sub/new.tmp", "new work")
	older := time.Now().Add(-time.Hour)
	for _, file := range []string{"sub/build/out", "sub/keep.tmp", "sub/build/tracked"} {
		requireNoError(t, os.Chtimes(filepath.Join(dir, file), older, older), "date fixture")
	}
	service := newTestService(Deps{})
	result, err := service.LoadDirectoryDiff(dir, uimodel.DiffOptions{})
	requireNoError(t, err, "group")
	checkout := requireCheckoutGroup(t, result)
	full, err := service.LoadDirectoryDiff(dir, uimodel.DiffOptions{IncludeCheckout: checkout})
	requireNoError(t, err, "include")
	requireFullCheckoutDiff(t, full)
	requireNoError(t, os.Remove(filepath.Join(dir, ".git", "logs", "HEAD")), "remove fixture reflog")
	fallback, err := service.LoadDirectoryDiff(dir, uimodel.DiffOptions{})
	requireNoError(t, err, "fallback")
	if fallback.PreviouslyIgnored != nil || fallback.Summary.FileCount != 4 {
		t.Fatal("missing history hid files")
	}
}

func requireCheckoutGroup(t *testing.T, result model.DiffResult) string {
	t.Helper()
	g := result.PreviouslyIgnored
	if g == nil || g.From != "develop" || g.To != "main" || g.Included || !slices.Equal(g.Paths, []string{"sub/build/out"}) || result.Summary.FileCount != 3 || strings.Contains(result.RawDiff, "older content") {
		t.Fatalf("group=%+v summary=%+v", g, result.Summary)
	}
	return g.Checkout
}

func requireFullCheckoutDiff(t *testing.T, full model.DiffResult) {
	t.Helper()
	if full.PreviouslyIgnored == nil || !full.PreviouslyIgnored.Included || full.Summary.FileCount != 4 || !strings.Contains(full.RawDiff, "older content") {
		t.Fatal("full view did not restore content")
	}
}
