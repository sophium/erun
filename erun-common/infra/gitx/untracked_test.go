package gitx

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDesktopUntrackedWithNestedBuildExclusions(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ERUN_GIT_BIN", "")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "empty"))
	t.Setenv("XDG_CONFIG_HOME", dir)
	run := func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return out
	}
	run("init", "-q")
	run("config", "core.ignorecase", "true")
	for name, data := range map[string]string{
		".gitignore":                       "build/\n!**/src/main/**/build/\n*.sw?\n*.py[cod]\nfile[!0-9]\n",
		"mod/.gitignore":                   "Generated\\ Files/\n[Bb]in/\n",
		"mod/Generated Files/ignored":      "",
		"mod/Bin/ignored":                  "",
		"build/ignored":                    "",
		"src/main/build/keep":              "",
		"mod/src/main/a/b/build/keep":      "",
		"mod/src/test/build/ignored":       "",
		"mod/src/main/a/build/ignored.PYC": "",
		"mod/temp.swp":                     "",
		"mod/temp.swpp":                    "",
		"mod/test.pyx":                     "",
		"file1":                            "",
		"filex":                            "",
	} {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run("add", ".gitignore")
	args := []string{"ls-files", "--others", "--exclude-standard", "-z"}
	want := run(args...)
	t.Setenv("PATH", t.TempDir())
	var got bytes.Buffer
	if err := GitCommandRunner(dir, &got, nil, args...); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), want) {
		t.Fatalf("native %q, git %q", got.String(), want)
	}
}
