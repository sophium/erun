//go:build darwin && cgo

package codesign

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestNativeSignatureMatchesDisplay(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fixture with spaces")
	data, err := os.ReadFile("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ERUN_CODESIGN_BIN", "")
	for _, want := range []bool{true, false} {
		if !want {
			if out, err := exec.Command("/usr/bin/codesign", "--remove-signature", path).CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
		}
		if err := exec.Command("/usr/bin/codesign", "-d", path).Run(); (err == nil) != want {
			t.Fatalf("fixture signature: %v", err)
		}
		t.Run(map[bool]string{true: "signed", false: "unsigned"}[want], func(t *testing.T) {
			t.Setenv("PATH", dir)
			if got, _, err := hostArtifactIsSigned(path, func(string, string, ...string) {}); err != nil || got != want {
				t.Fatal(got, err)
			}
		})
	}
}
