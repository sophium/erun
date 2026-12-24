package podruntime

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/infra/activity/records"
)

// RunSSHProxy forwards SSH traffic until cancellation or a listener failure.
func RunSSHProxy(ctx context.Context, params model.SSHProxyParams) error {
	params.Tenant = strings.TrimSpace(params.Tenant)
	params.Environment = strings.TrimSpace(params.Environment)
	params.ListenAddress = strings.TrimSpace(params.ListenAddress)
	params.TargetAddress = strings.TrimSpace(params.TargetAddress)
	if params.Tenant == "" || params.Environment == "" {
		return fmt.Errorf("activity proxy requires a tenant and environment")
	}
	if params.ListenAddress == "" || params.TargetAddress == "" {
		return fmt.Errorf("activity proxy requires listen and target addresses")
	}
	if params.IdleTrafficBytes < 0 {
		return fmt.Errorf("idle traffic threshold must not be negative")
	}

	listener, err := net.Listen("tcp", params.ListenAddress)
	if err != nil {
		return err
	}
	return serveSSHProxy(ctx, listener, params)
}

func serveSSHProxy(parent context.Context, listener net.Listener, params model.SSHProxyParams) error {
	ctx, cancel := context.WithCancel(parent)
	var sessions sync.WaitGroup
	defer sessions.Wait()
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	defer func() { _ = listener.Close() }()
	recorder := &sshActivityRecorder{
		tenant:           params.Tenant,
		environment:      params.Environment,
		idleTrafficBytes: params.IdleTrafficBytes,
	}
	for {
		client, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		sessions.Add(1)
		go func() { defer sessions.Done(); proxySSHActivityConnection(ctx, client, params.TargetAddress, recorder) }()
	}
}

func proxySSHActivityConnection(ctx context.Context, client net.Conn, targetAddress string, recorder *sshActivityRecorder) {
	defer func() {
		_ = client.Close()
	}()
	target, err := (&net.Dialer{}).DialContext(ctx, "tcp", targetAddress)
	if err != nil {
		return
	}
	defer func() {
		_ = target.Close()
	}()

	// Key by client IP only: port-forward opens a new source port per stream.
	clientAddress := extractRemoteHost(client.RemoteAddr())

	var wg sync.WaitGroup
	closeBoth := func() {
		_ = client.Close()
		_ = target.Close()
	}
	stop := context.AfterFunc(ctx, closeBoth)
	defer stop()
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer closeBoth()
		_, _ = io.Copy(&activityRecordingWriter{writer: target, recorder: recorder, address: clientAddress}, client)
	}()
	go func() {
		defer wg.Done()
		defer closeBoth()
		_, _ = io.Copy(&activityRecordingWriter{writer: client, recorder: recorder, address: clientAddress}, target)
	}()
	wg.Wait()
	recorder.Flush()
}

func extractRemoteHost(addr net.Addr) string {
	if addr == nil {
		return ""
	}
	raw := strings.TrimSpace(addr.String())
	if raw == "" {
		return ""
	}
	host, _, err := net.SplitHostPort(raw)
	if err == nil {
		return strings.TrimSpace(host)
	}
	return raw
}

type activityRecordingWriter struct {
	writer   io.Writer
	recorder *sshActivityRecorder
	address  string
}

func (w *activityRecordingWriter) Write(data []byte) (int, error) {
	n, err := w.writer.Write(data)
	if n > 0 {
		w.recorder.Record(w.address, int64(n))
	}
	return n, err
}

type sshActivityRecorder struct {
	tenant           string
	environment      string
	idleTrafficBytes int64

	mu              sync.Mutex
	pending         int64
	pendingByClient map[string]int64
	lastSave        time.Time
}

func (r *sshActivityRecorder) Record(address string, bytes int64) {
	if bytes <= 0 {
		return
	}
	r.mu.Lock()
	r.pending += bytes
	if address != "" {
		if r.pendingByClient == nil {
			r.pendingByClient = make(map[string]int64)
		}
		r.pendingByClient[address] += bytes
	}
	if !r.lastSave.IsZero() && time.Since(r.lastSave) < time.Second {
		r.mu.Unlock()
		return
	}
	pending := r.pending
	pendingByClient := r.pendingByClient
	r.pending = 0
	r.pendingByClient = nil
	r.lastSave = time.Now()
	r.mu.Unlock()
	r.save(pending, pendingByClient)
}

func (r *sshActivityRecorder) Flush() {
	r.mu.Lock()
	pending := r.pending
	pendingByClient := r.pendingByClient
	r.pending = 0
	r.pendingByClient = nil
	if pending > 0 {
		r.lastSave = time.Now()
	}
	r.mu.Unlock()
	r.save(pending, pendingByClient)
}

// save marks bytes Seen, not active: the proxy cannot tell interactive traffic
// from sync or reconnects; the in-pod pty check advances LastActivity.
func (r *sshActivityRecorder) save(bytes int64, byClient map[string]int64) {
	if bytes <= r.idleTrafficBytes {
		return
	}
	_ = records.RecordEnvironmentActivity(model.EnvironmentActivityParams{
		Tenant:        r.tenant,
		Environment:   r.environment,
		Kind:          config.ActivityKindSSH,
		Seen:          true,
		Bytes:         bytes,
		ClientUpdates: clientUpdatesFromMap(byClient),
	})
}

func clientUpdatesFromMap(byClient map[string]int64) []model.EnvironmentActivityClientUpdate {
	if len(byClient) == 0 {
		return nil
	}
	updates := make([]model.EnvironmentActivityClientUpdate, 0, len(byClient))
	for address, bytes := range byClient {
		if bytes <= 0 {
			continue
		}
		updates = append(updates, model.EnvironmentActivityClientUpdate{Address: address, Bytes: bytes})
	}
	return updates
}
