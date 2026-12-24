//go:build linux || (darwin && cgo)

package core

import (
	"net"
	"os"
	"testing"
)

func TestNativeHoldersWithoutTools(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatal("expected TCP listener")
	}
	if pid := LocalTCPListenerPID(addr.Port); pid != os.Getpid() {
		t.Errorf("listener pid %d, want %d", pid, os.Getpid())
	}
	f, err := os.CreateTemp(t.TempDir(), "log")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if !FileHeldByProcess(f.Name()) {
		t.Error("could not find open log")
	}
}
