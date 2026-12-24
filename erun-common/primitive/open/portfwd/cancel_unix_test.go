//go:build !windows

package portfwd

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/sophium/erun/erun-common/base/core"
)

// A listener that has not bound successfully is still owned by the caller.
func TestCancelStartingForwardReapsChild(t *testing.T) {
	dir := t.TempDir()
	stub := filepath.Join(dir, "kubectl")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nexec /bin/sleep 15\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("__CFBundleIdentifier", "")
	t.Setenv("ERUN_KUBECTL_BIN", stub)
	port := freeForwardPort(t)
	path := filepath.Join(dir, "state.json")
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := startMCPPortForward(core.Context{Parent: parent}, path, McpPortForwardState{LocalPort: port}, nil, port)
		done <- err
	}()
	deadline := time.Now().Add(3 * time.Second)
	var pid int
	for pid <= 0 {
		state, _ := LoadMCPPortForwardState(path)
		pid = state.ProcessID
		if time.Now().After(deadline) {
			t.Fatal("forward never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("forward startup outlived cancellation")
	}
	for syscall.Kill(pid, 0) != syscall.ESRCH {
		if time.Now().After(deadline) {
			t.Fatalf("PID %d survived cancellation", pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func freeForwardPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr, ok := l.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatal("expected TCP listener")
	}
	port := addr.Port
	_ = l.Close()
	return port
}
