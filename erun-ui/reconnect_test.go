package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/adrg/xdg"
	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/command/lifecycle/stop"
	"github.com/sophium/erun/erun-common/primitive/open/portfwd"
)

func TestDesktopReconnectWithoutCLI(t *testing.T) {
	t.Cleanup(xdg.Reload)
	dir := withOrchestratorConfigHome(t)
	t.Setenv("APPDATA", dir)
	t.Setenv("LOCALAPPDATA", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	xdg.Reload()
	t.Setenv("PATH", dir)
	t.Setenv("ERUN_APP_CLI", "")
	t.Setenv("ERUN_KUBECTL_BIN", "")
	t.Setenv("KUBECONFIG", filepath.Join(dir, "kube"))
	result := config.OpenResult{Tenant: "team", Environment: "dev", EnvConfig: config.EnvConfig{Name: "dev", Type: config.EnvironmentTypeRemoteAgent, KubernetesContext: "fixture"}}
	target := stop.RuntimeScaleTargetForResult(result)
	var replicas atomic.Int32
	blocked := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("unexpected write: %s", r.Method)
			w.WriteHeader(403)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		count := replicas.Load()
		if count == -2 {
			blocked <- struct{}{}
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
			return
		}
		if count < 0 || !strings.HasSuffix(r.URL.Path, "/deployments/"+target.ReleaseName) {
			w.WriteHeader(404)
			fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`)
			return
		}
		fmt.Fprintf(w, `{"kind":"Deployment","apiVersion":"apps/v1","metadata":{"name":%q},"spec":{"replicas":%d}}`, target.ReleaseName, count)
	}))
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
    user: local
current-context: fixture
users:
- name: local
  user: {}
`, server.URL)
	if err := os.WriteFile(os.Getenv("KUBECONFIG"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	app := NewApp(erunUIDeps{store: newOrchestratorStubStore(dir), resolveCLIPath: func() string { t.Fatal("unexpected CLI resolution"); return "" }})
	for _, tc := range []struct {
		count int32
		want  string
	}{{0, "is stopped"}, {-1, "is not deployed"}} {
		replicas.Store(tc.count)
		err := app.deps.reconnectMCP(context.Background(), result, nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("expected %q, got %v", tc.want, err)
		}
	}
	if err := config.SaveERunConfig(config.ERunConfig{}); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveTenantConfig(model.TenantConfig{Name: result.Tenant}); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveEnvConfig(result.Tenant, result.EnvConfig); err != nil {
		t.Fatal(err)
	}
	edge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer edge.Close()
	port := edge.Listener.Addr().(*net.TCPAddr).Port
	result.LocalPorts = model.EnvironmentLocalPorts{RangeStart: port, MCP: port}
	path, err := portfwd.McpPortForwardStatePath(result.Tenant, result.Environment, false)
	if err != nil || !strings.HasPrefix(path, dir+string(os.PathSeparator)) {
		t.Fatalf("unexpected state path %q %v", path, err)
	}
	if err := portfwd.SaveMCPPortForwardState(path, portfwd.McpPortForwardState{Tenant: result.Tenant, Environment: result.Environment, Namespace: target.Namespace, KubernetesContext: "fixture", LocalPort: port}); err != nil {
		t.Fatal(err)
	}
	replicas.Store(1)
	var trace strings.Builder
	if err := app.deps.reconnectMCP(context.Background(), result, func(line string) { trace.WriteString(line) }); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(trace.String(), "get deployment") {
		t.Fatal(trace.String())
	}
	replicas.Store(-2)
	done := make(chan error, 1)
	go func() { done <- app.deps.ensureMCP(context.Background(), result) }()
	select {
	case <-blocked:
	case <-time.After(3 * time.Second):
		t.Fatal("missing deployment request")
	}
	app.shutdown(context.Background())
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled reconnect succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("deployment request survived quit")
	}
}
