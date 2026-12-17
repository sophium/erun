package terminal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	configpkg "github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-ui/internal/uimodel"
)

func newDropTestService(t *testing.T, saved *PasteParams) (*Service, int) {
	t.Helper()
	store := stubUIStore{
		tenants: map[string]model.TenantConfig{
			"erun": {Name: "erun", DefaultEnvironment: "local"},
		},
		envs: map[string]configpkg.EnvConfig{
			"erun/local": {Name: "local", LocalRepoPath: t.TempDir(), KubernetesContext: "rancher-desktop"},
		},
	}
	app := newTestService(Deps{
		Store: store,
		SavePastedFile: func(params PasteParams) (string, error) {
			*saved = params
			return "/home/erun/.codex/attachments/paste-" + params.Name, nil
		},
	})
	t.Cleanup(func() { closeTestService(app) })

	selection := uimodel.Selection{Tenant: "erun", Environment: "local"}
	app.mu.Lock()
	app.nextSerial++
	serial := app.nextSerial
	managed := &Session{
		PTY:       newStubTerminalSession(),
		Selection: selection,
		Key:       openSessionKey(selection, 0),
		Serial:    serial,
	}
	app.sessions[managed.Key] = managed
	app.mu.Unlock()
	return app, serial
}

// The native window drop hands over host paths, not file contents.
func TestSaveDroppedFileCopiesTheHostFileIntoCurrentRuntime(t *testing.T) {
	var saved PasteParams
	app, serial := newDropTestService(t, &saved)

	hostPath := filepath.Join(t.TempDir(), "Screenshot 2026-12-09.png")
	png := []byte("\x89PNG\r\n\x1a\nbody")
	if err := os.WriteFile(hostPath, png, 0o600); err != nil {
		t.Fatal(err)
	}

	result, err := app.SaveDroppedFile(serial, hostPath)
	if err != nil {
		t.Fatalf("SaveDroppedFile failed: %v", err)
	}
	if result.Path != "/home/erun/.codex/attachments/paste-Screenshot 2026-12-09.png" {
		t.Fatalf("unexpected dropped file path: %q", result.Path)
	}
	if string(saved.Data) != string(png) {
		t.Fatalf("unexpected saved data: %q", string(saved.Data))
	}
	if saved.MIMEType != "image/png" || saved.Name != "Screenshot 2026-12-09.png" {
		t.Fatalf("unexpected saved metadata: %+v", saved)
	}
	if saved.Result.Tenant != "erun" || saved.Result.Environment != "local" {
		t.Fatalf("unexpected resolved target: %+v", saved.Result)
	}
}

func TestSaveDroppedFileRefusesWhatIsNotOneFile(t *testing.T) {
	var saved PasteParams
	app, serial := newDropTestService(t, &saved)

	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		path string
		want string
	}{
		"a folder":        {path: dir, want: "is a folder"},
		"a relative path": {path: "notes.txt", want: "is not absolute"},
		"a missing file":  {path: filepath.Join(dir, "gone.png"), want: "read dropped file"},
		"an empty file":   {path: empty, want: "is empty"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := app.SaveDroppedFile(serial, tc.path); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("SaveDroppedFile(%q) error = %v, want it to mention %q", tc.path, err, tc.want)
			}
		})
	}
	if saved.Name != "" {
		t.Fatalf("a refused drop must not copy anything, copied %+v", saved)
	}
}

func TestDroppedFileMIMETypeFallsBackToContentSniffing(t *testing.T) {
	if got := droppedFileMIMEType("photo.JPG", []byte("x")); got != "image/jpeg" {
		t.Fatalf("extension type = %q", got)
	}
	if got := droppedFileMIMEType("noext", []byte("%PDF-1.7 body")); got != "application/pdf" {
		t.Fatalf("sniffed type = %q", got)
	}
}
