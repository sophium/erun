//go:build darwin && cgo

package codesign

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNativeAdHocSignatureWithoutCLI(t *testing.T) {
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "fixture")
	if err = os.WriteFile(path, data, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if err = nativeSign(path, ""); err != nil {
		t.Fatal(err)
	}
	if signed, ok := nativeSignature(path); !ok || !signed {
		t.Fatal("missing signature")
	}
}
