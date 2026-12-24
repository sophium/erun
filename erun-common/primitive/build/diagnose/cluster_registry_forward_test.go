package diagnose

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/infra/kube"
)

// client-go reads the service directly, without a child stdout pipe to drain.
func TestRegistryForwardWithoutKubectl(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("ERUN_KUBECTL_BIN", "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/namespaces/dev/services/registry" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","message":"registry fixture missing","code":404}`)
	}))
	defer server.Close()
	file := filepath.Join(dir, "kube")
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
	if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", file)
	var trace bytes.Buffer
	ctx := core.Context{Logger: core.NewLogger(0).WithTraceSink(&trace)}
	var forwards kube.ClusterRegistryForwards
	defer forwards.Close()
	_, err := forwards.Start(ctx, "fixture", "dev", "registry", 5000)
	if err == nil || !strings.Contains(err.Error(), "registry fixture missing") {
		t.Fatalf("expected service lookup error, got %v", err)
	}
	if !strings.Contains(trace.String(), "kubectl --context fixture -n dev port-forward svc/registry :5000") {
		t.Fatalf("trace %q", trace.String())
	}
}
