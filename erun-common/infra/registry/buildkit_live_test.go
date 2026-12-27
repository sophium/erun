package registry

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Run explicitly against a test Engine. A scratch build needs no registry,
// creates no tagged image, and exercises both control and session transports.
func TestBuildKitEngineWithoutCLI(t *testing.T) {
	if os.Getenv("ERUN_TEST_BUILDKIT") != "1" {
		t.Skip("requires a Docker test engine")
	}
	dir, dest := t.TempDir(), t.TempDir()
	for name, value := range map[string]string{"Dockerfile": "FROM scratch\nCOPY fixture /result\n", "fixture": "erun"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	platforms, err := BuilderPlatforms(ctx)
	if err != nil || len(platforms) == 0 {
		t.Fatalf("BuildKit workers: %v %v", platforms, err)
	}
	var out strings.Builder
	if err = BuildImage(ctx, []string{"build", "--progress=plain", "--provenance=false", "--output", "type=local,dest=" + dest, "."}, dir, &out); err != nil {
		t.Fatalf("BuildKit: %v\n%s", err, out.String())
	}
	data, err := os.ReadFile(filepath.Join(dest, "result"))
	if err != nil || string(data) != "erun" {
		t.Fatalf("export: %q %v", data, err)
	}
}
