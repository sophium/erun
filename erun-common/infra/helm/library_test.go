package helm

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"helm.sh/helm/v4/pkg/chart/v2/loader"
)

func TestPackageWithoutHelmBinary(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("ERUN_HELM_BIN", "")
	chart := filepath.Join(dir, "example")
	if err := os.Mkdir(chart, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chart, "Chart.yaml"), []byte("apiVersion: v2\nname: example\nversion: 0.1.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	spec := HelmChartPublishSpec{ChartPath: chart, ChartName: "example", Version: "1.2.3"}
	if err := chartOperation(spec.packageCommand(), io.Discard); err != nil {
		t.Fatal(err)
	}
	c, err := loader.Load(spec.tgzPath())
	if err != nil {
		t.Fatal(err)
	}
	if c.Metadata.Version != spec.Version || c.Metadata.AppVersion != spec.Version {
		t.Fatalf("incorrect packaged versions: %+v", c.Metadata)
	}
}
