//go:build darwin || linux

package diskheadroom

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDockerDiskWithoutUtilities(t *testing.T) {
	root := t.TempDir()
	server := diskFixture(t, root)
	defer server.Close()
	t.Setenv("PATH", root)
	t.Setenv("ERUN_DOCKER_BIN", "")
	t.Setenv("ERUN_DF_BIN", "")
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", "tcp"+strings.TrimPrefix(server.URL, "http"))
	got, err := DockerRootDiskBytes(DiskHeadroomTimeouts{Read: 5 * time.Second})
	if err != nil || got.Path != root || got.Total == 0 || got.Free > got.Total {
		t.Fatal(got, err)
	}
	if n, err := DockerReclaimableBytes(5 * time.Second); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

func diskFixture(t *testing.T, root string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("API-Version", "1.48")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/_ping":
			return
		case strings.HasSuffix(r.URL.Path, "/info"):
			_ = json.NewEncoder(w).Encode(map[string]string{"DockerRootDir": root})
		case strings.HasSuffix(r.URL.Path, "/system/df"):
			_ = json.NewEncoder(w).Encode(map[string]any{"Images": []any{}, "Containers": []any{}, "Volumes": []any{}, "BuildCache": []any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	return server
}
