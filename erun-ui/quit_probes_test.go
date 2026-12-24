//go:build !windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/command/lifecycle/stop"
)

// The reconnect child holds the CLI's output pipe, so killing only the CLI
// cannot make this test pass. The separate deployment read has no CLI parent.
func TestQuitDrainsReconnectTreeAndDeploymentRead(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PROBE_DIR", dir)
	script := filepath.Join(dir, "probe")
	if err := os.WriteFile(script, []byte(`#!/bin/sh
if [ "$1" = open ]; then
 echo "$$" > "$PROBE_DIR/parent"
 "$0" nested &
 wait
else
 echo "$$" > "$PROBE_DIR/$1"
 exec /bin/sleep 12
fi
`), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ERUN_KUBECTL_BIN", script)
	t.Setenv("ERUN_APP_CLI", script)
	app := NewApp(erunUIDeps{store: newOrchestratorStubStore(t.TempDir()), resolveCLIPath: func() string { return script }})
	done := make(chan error, 2)
	go func() { done <- app.deps.reconnectMCP(context.Background(), config.OpenResult{}, nil) }()
	go func() { _, err := app.deps.readRuntimeRunState(core.Context{}, stop.RuntimeScaleTarget{}); done <- err }()
	waitForQuitProbes(t, dir)
	app.shutdown(context.Background())
	for range 2 {
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("cancelled probe returned success")
			}
		case <-time.After(time.Second):
			t.Fatal("probe or child survived shutdown")
		}
	}
	assertQuitProbeExit(t, dir)
	if err := app.deps.ensureMCP(context.Background(), config.OpenResult{}); err == nil {
		t.Fatal("late reconnect succeeded")
	}
}

func waitForQuitProbes(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{"nested", "get"} {
		deadline := time.Now().Add(4 * time.Second)
		for {
			if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("missing %s probe", name)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

func assertQuitProbeExit(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{"parent", "nested", "get"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil || pid <= 0 {
			t.Fatalf("invalid %s PID", name)
		}
		deadline := time.Now().Add(2 * time.Second)
		for syscall.Kill(pid, 0) != syscall.ESRCH {
			if time.Now().After(deadline) {
				t.Fatalf("%s PID %d survived shutdown", name, pid)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}
