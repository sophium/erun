//go:build darwin && cgo

package envops

import "testing"

func TestNativeHostOpenRejectsInvalidPathsWithoutFallback(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, args := range [][]string{{"bad\x00path"}, {"-R", "bad\x00path"}} {
		if handled, err := nativeHostOpen("open", args); !handled || err == nil {
			t.Fatal(handled, err)
		}
	}
	if handled, _ := nativeHostOpen("open", []string{"-a", "Other"}); handled {
		t.Fatal("unexpected argument shape accepted")
	}
}
