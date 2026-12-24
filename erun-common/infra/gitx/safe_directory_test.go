//go:build !windows

package gitx

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sophium/erun/erun-common/base/core"
)

func TestSafeDirectoryPreservesConfigAndLock(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("requires Git reference implementation")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "gitconfig")
	t.Setenv("ERUN_GIT_BIN", "")
	t.Setenv("GIT_CONFIG_GLOBAL", file)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("PATH", dir)
	ctx := core.StderrOnlyContext()
	const before = "# keep me\n[safe]\n directory = /previous"
	if err := os.WriteFile(file, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "a #\"quote\\path")
	for i := 0; i < 2; i++ {
		if ok, err := EnsureSafeDirectory(ctx, target); !ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	actual, err := exec.Command(git, "config", "--global", "--get-all", "safe.directory").Output()
	if err != nil || string(actual) != "/previous\n"+target+"\n" {
		t.Fatalf("git: %q %v", actual, err)
	}
	assertConfigLock(t, ctx, file, before)
}

func assertConfigLock(t *testing.T, ctx core.Context, file, before string) {
	t.Helper()
	if err := os.WriteFile(file+".lock", []byte("busy"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ok, err := EnsureSafeDirectory(ctx, "/new"); !ok || !os.IsExist(err) {
		t.Fatal(ok, err)
	}
	if data, err := os.ReadFile(file + ".lock"); err != nil || string(data) != "busy" {
		t.Fatal(string(data), err)
	}
	if data, err := os.ReadFile(file); err != nil || !strings.HasPrefix(string(data), before) || strings.Contains(string(data), "/new") {
		t.Fatal(string(data), err)
	}
}
