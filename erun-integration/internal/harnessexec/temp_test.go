package harnessexec

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSuiteCleanupOnlyRemovesOwnedDirectories(t *testing.T) {
	var files tempFiles
	external := t.TempDir()
	t.Setenv("GOCOVERDIR", external)
	var dirs []string
	for _, pattern := range []string{"erun-integration-bin-", "erun-integration-emcp-bin-", "erun-integration-cover-"} {
		dir, err := files.create(pattern)
		if err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, dir)
		if err := os.WriteFile(filepath.Join(dir, "partial"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dirs = append(dirs, files.root)
	if err := files.cleanup(); err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("after cleanup stat %s: %v", dir, err)
		}
	}
	if _, err := os.Stat(external); err != nil {
		t.Fatal(err)
	}
}
