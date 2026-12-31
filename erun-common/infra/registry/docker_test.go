package registry

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDockerInspectWithoutDockerBinary(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("API-Version", "1.48")
		if r.URL.Path == "/_ping" {
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/images/example/json") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{\"Id\":\"test-image\",\"Architecture\":\"arm64\"}")
	}))
	defer server.Close()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("ERUN_DOCKER_BIN", "")
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", "tcp"+strings.TrimPrefix(server.URL, "http"))
	var out strings.Builder
	if err := Docker(context.Background(), []string{"image", "inspect", "example"}, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "test-image") {
		t.Fatalf("unexpected image: %s", out.String())
	}
}

func TestDockerDoctorPrunesOnlyRequestedStore(t *testing.T) {
	for _, tc := range []struct {
		args []string
		path string
	}{
		{[]string{"image", "prune", "-a", "-f"}, "/images/prune"},
		{[]string{"container", "prune", "-f"}, "/containers/prune"},
		{[]string{"builder", "prune", "-a", "-f"}, "/build/prune"},
	} {
		t.Run(tc.args[0], func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("API-Version", "1.48")
				if r.URL.Path == "/_ping" {
					return
				}
				if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, tc.path) {
					t.Errorf("unexpected %s %s", r.Method, r.URL)
					http.NotFound(w, r)
					return
				}
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, "{}")
			}))
			defer server.Close()
			t.Setenv("PATH", t.TempDir())
			t.Setenv("ERUN_DOCKER_BIN", "")
			t.Setenv("DOCKER_CONTEXT", "")
			t.Setenv("DOCKER_HOST", "tcp"+strings.TrimPrefix(server.URL, "http"))
			if err := Docker(context.Background(), tc.args, nil, io.Discard, io.Discard); err != nil || calls.Load() != 1 {
				t.Fatal(err, calls.Load())
			}
		})
	}
}

func TestDockerInfoBuildFieldsWithoutDockerBinary(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("API-Version", "1.48")
		if r.URL.Path == "/_ping" {
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/info") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"OperatingSystem":"OrbStack","DockerRootDir":"/var/lib/docker"}`)
	}))
	defer server.Close()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("ERUN_DOCKER_BIN", "")
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", "tcp"+strings.TrimPrefix(server.URL, "http"))
	for field, want := range map[string]string{"{{.OperatingSystem}}": "OrbStack", "{{.DockerRootDir}}": "/var/lib/docker"} {
		var out strings.Builder
		if err := Docker(context.Background(), []string{"info", "-f", field}, nil, &out, io.Discard); err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(out.String()) != want {
			t.Fatalf("%s returned %q", field, out.String())
		}
	}
}
