package registry

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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
