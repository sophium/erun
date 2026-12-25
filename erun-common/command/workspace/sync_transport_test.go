package workspace

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMirrorNoImplicitSSH(t *testing.T) {
	t.Setenv("ERUN_SSH_BIN", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	var trace string
	ctx := WithMirrorTrace(t.Context(), func(name string, args ...string) { trace = name + " " + strings.Join(args, " ") })
	_, err := mirrorOutput(ctx, "missing", "secret-command", nil)
	if err == nil || !strings.Contains(err.Error(), "loopback SSH entry") || !strings.HasPrefix(trace, "ssh ") || strings.Contains(trace, "secret-command") {
		t.Fatalf("trace %q error %v", trace, err)
	}
}

// Opt-in smoke test against an existing read-only mirror source. Never write
// to the operator's mirror and never invoke external utilities on the host.
func TestNativeMirrorLive(t *testing.T) {
	alias := os.Getenv("ERUN_TEST_MIRROR_ALIAS")
	if alias == "" {
		t.Skip("requires running ERun SSH endpoint")
	}
	t.Setenv("ERUN_SSH_BIN", "")
	t.Setenv("PATH", t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	ctx, release := WithSyncTransport(ctx)
	defer release()
	if err := WorkspaceSyncSSHReady(ctx, alias); err != nil {
		t.Fatal(err)
	}
	transport, ok := ctx.Value(syncTransportKey{}).(*syncTransport)
	if !ok {
		t.Fatal("missing transport")
	}
	first := transport.client
	for range 2 {
		files, err := remoteWorkspaceGitVisibleFiles(ctx, alias, os.Getenv("ERUN_TEST_MIRROR_PATH"))
		if err != nil || len(files) == 0 || transport.client != first {
			t.Fatalf("files %d, reused %v, error %v", len(files), transport.client == first, err)
		}
		t.Logf("listed %d files", len(files))
	}
	release()
	if transport.client != nil {
		t.Fatal("worker retained client")
	}
}
