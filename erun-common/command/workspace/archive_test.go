package workspace

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestUnpackWorkspaceArchive(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires symlinks")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	stamp := time.Unix(1700000000, 0)
	for _, h := range []*tar.Header{
		{Name: "bin/tool", Typeflag: tar.TypeReg, Mode: 0o755, Size: 2, ModTime: stamp},
		{Name: "alias", Typeflag: tar.TypeSymlink, Linkname: "bin/tool"},
		{Name: "link", Typeflag: tar.TypeLink, Linkname: "bin/tool"},
	} {
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := w.Write([]byte("ok")); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := unpackWorkspaceArchive(&b, dir); err != nil {
		t.Fatal(err)
	}
	checkArchiveFiles(t, dir, stamp)
}

func TestArchiveRejectsEscape(t *testing.T) {
	for _, name := range []string{"../outside", "/outside", ".git/config"} {
		var b bytes.Buffer
		w := tar.NewWriter(&b)
		if err := w.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := unpackWorkspaceArchive(&b, t.TempDir()); err == nil {
			t.Fatal(name)
		}
	}
}

func checkArchiveFiles(t *testing.T, dir string, stamp time.Time) {
	t.Helper()
	for _, name := range []string{"bin/tool", "alias", "link"} {
		file := filepath.Join(dir, name)
		data, err := os.ReadFile(file)
		if err != nil || string(data) != "ok" {
			t.Fatal(name, err)
		}
		info, err := os.Stat(file)
		if err != nil || info.Mode().Perm() != 0o755 || !info.ModTime().Equal(stamp) {
			t.Fatal(name, info, err)
		}
	}
}
