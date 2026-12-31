package integration

import (
	"fmt"
	"os"
	"testing"

	"github.com/sophium/erun/erun-integration/internal/harnessexec"
)

func TestMain(m *testing.M) {
	code := m.Run()
	if err := harnessexec.CleanupSuite(); err != nil {
		fmt.Fprintln(os.Stderr, "clean up integration helpers:", err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}
