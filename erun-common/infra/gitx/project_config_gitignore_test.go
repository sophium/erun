package gitx

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/sophium/erun/erun-common/base/core"
)

func TestProjectIgnoreMatchesGitWithoutTools(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("requires Git reference implementation")
	}
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "empty"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("ERUN_GIT_BIN", "")
	run := func(args ...string) error { cmd := exec.Command(git, args...); cmd.Dir = dir; return cmd.Run() }
	if err := run("init", "-q"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".erun"), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name, value string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const rel = ".erun/config.yaml"
	write(rel, "")
	checkIgnoreCases(t, dir, rel, run, write)
}

func checkIgnoreCases(t *testing.T, dir, rel string, run func(...string) error, write func(string, string)) {
	t.Helper()
	for _, tc := range []struct{ name, root, child string }{
		{"empty", "", ""},
		{"bare", ".erun/\n!.erun/config.yaml\n", ""},
		{"negation", ".erun/*\n!.erun/config.yaml\n", ""},
		{"child", "*.yaml", "!config.yaml"},
		{"anchored", "/config.yaml", ""},
		{"recursive", "**/config.yaml", ""},
		{"middle", ".erun/**/config.yaml", ""},
		{"tracked", ".erun/", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(".gitignore", tc.root)
			write(".erun/.gitignore", tc.child)
			if tc.name == "tracked" {
				if err := run("add", "-f", rel); err != nil {
					t.Fatal(err)
				}
			}
			err := run("check-ignore", "-q", "--", rel)
			if err != nil && err.Error() != "exit status 1" {
				t.Fatal(err)
			}
			want := err == nil
			t.Setenv("PATH", dir)
			present, ignored, err := ProjectConfigGitIgnored(core.StderrOnlyContext(), dir)
			if err != nil || !present || ignored != want {
				t.Fatalf("got %t %t %v, want ignored=%t", present, ignored, err, want)
			}
		})
	}
}
