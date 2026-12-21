package dockerspec

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
)

func TestReleaseWithoutGHBinary(t *testing.T) {
	for _, mode := range []string{"create", "replace", "denied"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			t.Setenv("GH_REPO", "owner/repo")
			t.Setenv("GH_TOKEN", "fixture")
			t.Setenv("GH_HOST", "")
			t.Setenv("ERUN_GH_BIN", "")
			file := filepath.Join(dir, "pkg.deb")
			if err := os.WriteFile(file, []byte("package"), 0600); err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			var calls []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				path := strings.TrimPrefix(r.URL.Path, "/repos/owner/repo/releases")
				calls = append(calls, r.Method+path)
				if r.Header.Get("Authorization") != "Bearer fixture" {
					t.Error("missing authorization")
				}
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + path {
				case "GET/tags/v1.2.3":
					if mode == "denied" {
						w.WriteHeader(403)
						return
					}
					if mode == "create" {
						w.WriteHeader(404)
						return
					}
					fmt.Fprint(w, "{\"id\":1,\"assets\":[{\"id\":2,\"name\":\"pkg.deb\"}]}")
				case "DELETE/assets/2":
					w.WriteHeader(204)
				case "POST/1/assets":
					body, _ := io.ReadAll(r.Body)
					if string(body) != "package" || r.URL.Query().Get("name") != "pkg.deb" {
						t.Error("wrong asset")
					}
					fmt.Fprint(w, "{}")
				case "POST", "PATCH/1":
					body, _ := io.ReadAll(r.Body)
					if !strings.Contains(string(body), fmt.Sprintf("\"draft\":%t", r.Method == "POST")) {
						t.Errorf("draft state %s", body)
					}
					fmt.Fprint(w, "{\"id\":1}")
				default:
					t.Errorf("unexpected call %s", r.URL)
					w.WriteHeader(400)
				}
			}))
			defer server.Close()
			c, owner, repo, ok := releaseClient(dir)
			if !ok {
				t.Fatal("expected API")
			}
			c.BaseURL, _ = url.Parse(server.URL + "/")
			c.UploadURL = c.BaseURL
			err := uploadReleaseAssets(core.Context{}, c, owner, repo, model.ReleaseSpec{Version: "1.2.3"}, []string{file})
			if (err != nil) != (mode == "denied") {
				t.Fatalf("unexpected result %v", err)
			}
			want := map[string]string{"create": "GET/tags/v1.2.3 POST POST/1/assets PATCH/1", "replace": "GET/tags/v1.2.3 DELETE/assets/2 POST/1/assets", "denied": "GET/tags/v1.2.3"}
			mu.Lock()
			defer mu.Unlock()
			if strings.Join(calls, " ") != want[mode] {
				t.Fatalf("calls %v", calls)
			}
		})
	}
}
