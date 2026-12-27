package helm

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"helm.sh/helm/v4/pkg/action"
	"helm.sh/helm/v4/pkg/chart/common"
	"helm.sh/helm/v4/pkg/cli"
	"helm.sh/helm/v4/pkg/kube/fake"
	"helm.sh/helm/v4/pkg/registry"
	release "helm.sh/helm/v4/pkg/release/v1"
	"helm.sh/helm/v4/pkg/storage"
	"helm.sh/helm/v4/pkg/storage/driver"
)

func TestInstallAndUpgradeWithoutHelm(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("ERUN_HELM_BIN", "")
	if err := os.WriteFile(filepath.Join(dir, "Chart.yaml"), []byte("apiVersion: v2\nname: example\nversion: 1.0.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rc, err := registry.NewClient()
	if err != nil {
		t.Fatal(err)
	}
	cfg := action.NewConfiguration()
	cfg.RegistryClient = rc
	cfg.Releases = storage.Init(driver.NewMemory())
	cfg.KubeClient = &fake.FailingKubeClient{PrintingKubeClient: fake.PrintingKubeClient{Out: io.Discard}}
	cfg.Capabilities = common.DefaultCapabilities
	settings := cli.New()
	settings.SetNamespace("default")
	for revision, value := range []string{"001", "002"} {
		spec := CommandSpec{Name: "helm", Args: []string{"upgrade", "--install", "--wait", "--wait-for-jobs", "--server-side", "true", "--force-conflicts", "--namespace", "default", "--timeout", "1m", "--set-string", "id=" + value, "--set", "enabled=true", "--set-json", "ports=[1,2]", "demo", dir}}
		opts, err := parseUpgrade(spec)
		if err != nil {
			t.Fatal(err)
		}
		if err = opts.run(t.Context(), cfg, settings); err != nil {
			t.Fatal(err)
		}
		checkRelease(t, cfg, revision+1, value)
	}
}

func checkRelease(t *testing.T, cfg *action.Configuration, revision int, value string) {
	t.Helper()
	raw, err := cfg.Releases.Last("demo")
	if err != nil {
		t.Fatal(err)
	}
	r, ok := raw.(*release.Release)
	if !ok || r.Version != revision || r.Config["id"] != value || r.Config["enabled"] != true || r.Config["ports"] == nil {
		t.Fatalf("unexpected release %+v", raw)
	}
}
