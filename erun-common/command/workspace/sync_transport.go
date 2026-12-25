package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sophium/erun/erun-common/base/config/sshconfig"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"golang.org/x/crypto/ssh"
)

type (
	syncTransportKey struct{}
	traceKey         struct{}
)

func WithMirrorTrace(ctx context.Context, trace func(string, ...string)) context.Context {
	return context.WithValue(ctx, traceKey{}, trace)
}

type syncTransport struct {
	mu     sync.Mutex
	alias  string
	client *ssh.Client
}

// WithSyncTransport scopes the SSH connection to one mirror worker. A standalone
// sync pass owns a shorter-lived connection when there is no worker.
func WithSyncTransport(ctx context.Context) (context.Context, func()) {
	if ctx.Value(syncTransportKey{}) != nil {
		return ctx, func() {}
	}
	t := new(syncTransport)
	return context.WithValue(ctx, syncTransportKey{}, t), t.reset
}

func (t *syncTransport) reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.client != nil {
		_ = t.client.Close()
		t.client = nil
	}
}

func dialMirror(ctx context.Context, alias string) (*ssh.Client, error) {
	entries, err := sshconfig.ReadDefaultSSHHostEntries()
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Alias != alias {
			continue
		}
		// ERun forwards a pod's ephemeral SSH endpoint onto local loopback only.
		if !net.ParseIP(e.HostName).IsLoopback() || e.Port <= 0 || e.User == "" {
			break
		}
		return connectMirror(ctx, e)
	}
	return nil, fmt.Errorf("no ERun loopback SSH entry for %q, reopen the environment or set ERUN_SSH_BIN for custom aliases", alias)
}

func connectMirror(ctx context.Context, e model.SSHHostEntry) (*ssh.Client, error) {
	path := strings.Trim(e.IdentityFile, `"`)
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		path = filepath.Join(home, path[2:])
	}
	key, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read workspace identity (set ERUN_SSH_BIN for custom SSH authentication): %w", err)
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("parse workspace identity (set ERUN_SSH_BIN for agent authentication): %w", err)
	}
	addr := net.JoinHostPort(e.HostName, strconv.Itoa(e.Port))
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	c, ch, req, err := ssh.NewClientConn(conn, addr, &ssh.ClientConfig{User: e.User, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyCallback: ssh.InsecureIgnoreHostKey()})
	if !stop() {
		_ = conn.Close()
		return nil, ctx.Err()
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return ssh.NewClient(c, ch, req), nil
}

func runMirror(ctx context.Context, alias, script string, in io.Reader, out, stderr io.Writer) error {
	if trace, ok := ctx.Value(traceKey{}).(func(string, ...string)); ok {
		trace("ssh", workspaceSyncSSHArgs(alias, "<redacted>")...)
	}
	if core.HasBinaryOverride("ssh") {
		cmd := core.CommandContext(ctx, "ssh", workspaceSyncSSHArgs(alias, script)...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, stderr
		return cmd.Run()
	}
	ctx, closeTransport := WithSyncTransport(ctx)
	defer closeTransport()
	t, ok := ctx.Value(syncTransportKey{}).(*syncTransport)
	if !ok {
		return errors.New("missing mirror transport")
	}
	return t.run(ctx, alias, script, in, out, stderr)
}

func (t *syncTransport) run(ctx context.Context, alias, script string, in io.Reader, out, stderr io.Writer) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.client != nil && t.alias != alias {
		_ = t.client.Close()
		t.client = nil
	}
	if t.client == nil {
		client, err := dialMirror(ctx, alias)
		if err != nil {
			return err
		}
		t.alias, t.client = alias, client
	}
	client := t.client
	stop := context.AfterFunc(ctx, func() { _ = client.Close() })
	defer stop()
	session, err := client.NewSession()
	if err == nil {
		defer func() { _ = session.Close() }()
		session.Stdin, session.Stdout, session.Stderr = in, out, stderr
		err = session.Run(script)
	}
	if err != nil {
		var exit *ssh.ExitError
		if !errors.As(err, &exit) || ctx.Err() != nil {
			_ = client.Close()
			t.client = nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return err
}

func mirrorOutput(ctx context.Context, alias, script string, input []byte) ([]byte, error) {
	var out, detail bytes.Buffer
	err := runMirror(ctx, alias, script, bytes.NewReader(input), &out, &detail)
	if err != nil && detail.Len() > 0 {
		return detail.Bytes(), fmt.Errorf("%w: %s", err, strings.TrimSpace(detail.String()))
	}
	return out.Bytes(), err
}
