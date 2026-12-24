package podruntime

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/sophium/erun/erun-common/base/model"
)

func TestSSHProxyCancelsOpenSession(t *testing.T) {
	isolateMonitor(t)
	listen := func() *net.TCPListener {
		l, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		return l
	}
	upstream, proxy := listen(), listen()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- serveSSHProxy(ctx, proxy, model.SSHProxyParams{Tenant: "demo", Environment: "test", TargetAddress: upstream.Addr().String()})
	}()
	deadline := time.Now().Add(4 * time.Second)
	client, err := net.DialTimeout("tcp", proxy.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	_ = upstream.SetDeadline(deadline)
	server, err := upstream.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()
	_ = client.SetDeadline(deadline)
	_ = server.SetDeadline(deadline)
	assertProxyTraffic(t, client, server)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("proxy did not join active connections")
	}
	for _, conn := range []net.Conn{server, client} {
		if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
			t.Fatalf("expected closed stream, got %v", err)
		}
	}
	if conn, err := net.DialTimeout("tcp", proxy.Addr().String(), time.Second); err == nil {
		_ = conn.Close()
		t.Fatal("listener survived shutdown")
	}
}

func assertProxyTraffic(t *testing.T, client, server net.Conn) {
	t.Helper()
	for from, to := range map[net.Conn]net.Conn{client: server, server: client} {
		if _, err := io.WriteString(from, "ping"); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 4)
		if _, err := io.ReadFull(to, buf); err != nil || string(buf) != "ping" {
			t.Fatal(string(buf), err)
		}
	}
}
