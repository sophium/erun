package registry

import (
	"testing"
)

func TestBuildKitWithoutDockerCLI(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("EXAMPLE_SECRET", "fixture")
	args := []string{"build", "--platform", "linux/arm64", "--provenance=false", "--progress=plain", "--allow", "network.host", "-t", "example:dev", "--build-arg", "ERUN_VERSION=v1", "--secret", "id=fixture,env=EXAMPLE_SECRET", "-f", "path with spaces", "."}
	opts, err := buildOptions(args, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(opts.Exports) != 1 || opts.Exports[0].Attrs["name"] != "example:dev" || opts.Exports[0].Type != "moby" {
		t.Fatalf("image export: %v", opts.Exports)
	}
	if opts.FrontendAttrs["platform"] != "linux/arm64" || opts.FrontendAttrs["build-arg:ERUN_VERSION"] != "v1" || opts.FrontendAttrs["filename"] != "path with spaces" {
		t.Fatalf("frontend options: %v", opts.FrontendAttrs)
	}
	if len(opts.Session) != 1 || len(opts.AllowedEntitlements) != 1 {
		t.Fatal("missing secret session or entitlement")
	}
}

func TestBuildKitPackageOutputs(t *testing.T) {
	dir := t.TempDir()
	for _, output := range []string{"type=cacheonly", "type=local,dest=" + dir} {
		opts, err := buildOptions([]string{"build", "--target", "dist", "--output", output, "."}, dir)
		if err != nil {
			t.Fatal(err)
		}
		if output == "type=cacheonly" && len(opts.Exports) != 0 {
			t.Fatal("unexpected package export")
		}
		if output != "type=cacheonly" && (len(opts.Exports) != 1 || opts.Exports[0].OutputDir != dir) {
			t.Fatal("missing package destination")
		}
	}
}
