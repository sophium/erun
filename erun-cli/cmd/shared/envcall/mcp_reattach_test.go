package envcall

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/adrg/xdg"
	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
)

func TestReattachWithoutExecutableRefusesStopped(t *testing.T) {
	t.Cleanup(xdg.Reload)
	dir := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "PATH"} {
		t.Setenv(key, dir)
	}
	xdg.Reload()
	t.Setenv("ERUN_KUBECTL_BIN", "")
	t.Setenv("KUBECONFIG", filepath.Join(dir, "kube"))
	server := stoppedDeploymentServer(t)
	defer server.Close()
	data := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: local
  cluster:
    server: %s
contexts:
- name: fixture
  context:
    cluster: local
current-context: fixture
`, server.URL)
	if err := os.WriteFile(os.Getenv("KUBECONFIG"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveERunConfig(config.ERunConfig{}); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveTenantConfig(model.TenantConfig{Name: "team", DefaultEnvironment: "dev"}); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveEnvConfig("team", config.EnvConfig{Name: "dev", LocalRepoPath: dir, Type: config.EnvironmentTypeLocalAgent, KubernetesContext: "fixture", LocalPortRangeStart: 28100}); err != nil {
		t.Fatal(err)
	}
	c := core.StderrOnlyContext()
	if err := ReattachEnvironmentMCPChannel(c, "team", "dev"); err == nil || !strings.Contains(err.Error(), "is stopped") {
		t.Fatal(err)
	}
	parent, cancel := context.WithCancel(context.Background())
	cancel()
	c.Parent = parent
	if err := ReattachEnvironmentMCPChannel(c, "team", "dev"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func stoppedDeploymentServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/deployments/team-devops") {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"kind":"Deployment","apiVersion":"apps/v1","metadata":{"name":"team-devops"},"spec":{"replicas":0}}`)
	}))
}
