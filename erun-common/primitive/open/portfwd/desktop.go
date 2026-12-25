package portfwd

import (
	"context"
	"fmt"
	"log"
	"os"
	"sync"
	"time"

	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/infra/kube"
)

// Desktop listeners never publish a process record. A CLI reaper must never
// mistake the UI PID for an independently killable forwarding helper.
type desktopListener struct {
	spec   kubectlPortForwardArgv
	cancel context.CancelFunc
	ready  chan struct{}
	done   chan struct{}
}
type listenerSet struct {
	open      func(context.Context, kubectlPortForwardArgv, int, int) (*kube.LibraryPortForwardSession, error)
	mu        sync.Mutex
	closed    bool
	listeners map[int]*desktopListener
}

var desktop *listenerSet

// EnableDesktopListeners runs once before starting desktop workers.
func EnableDesktopListeners() {
	if os.Getenv("ERUN_DETACHED_FORWARDS") != "1" && !core.HasBinaryOverride("kubectl") {
		desktop = &listenerSet{open: openForwardSession, listeners: make(map[int]*desktopListener)}
	}
}

func CloseDesktopListeners() {
	if desktop != nil {
		desktop.close()
	}
}

func (m *listenerSet) close() {
	m.mu.Lock()
	m.closed = true
	var waits []chan struct{}
	for _, l := range m.listeners {
		l.cancel()
		waits = append(waits, l.done)
	}
	m.mu.Unlock()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for _, done := range waits {
		select {
		case <-done:
		case <-deadline.C:
			return
		}
	}
}

// EnsureDesktopListener defers existing foreign listeners to the normal
// adoption checks. Only the initial bind belongs to the requesting context.
func EnsureDesktopListener(c core.Context, args []string, local int, probe func(int) bool) (bool, error) {
	if desktop == nil || c.DryRun {
		return false, nil
	}
	spec, ok := parseKubectlPortForwardArgv(append([]string{"kubectl"}, args...))
	var port, remote int
	if !ok || !loopbackTarget(spec) {
		return true, fmt.Errorf("invalid desktop port forward")
	}
	if _, err := fmt.Sscanf(spec.PortPair, "%d:%d", &port, &remote); err != nil || port != local || local <= 0 || remote <= 0 || remote > 65535 {
		return true, fmt.Errorf("invalid desktop port pair")
	}
	c.TraceCommand("", "kubectl", args...)
	return desktop.ensure(c.OperationContext(), spec, local, remote, probe)
}

func (m *listenerSet) ensure(parent context.Context, spec kubectlPortForwardArgv, local, remote int, probe func(int) bool) (bool, error) {
	for {
		if err := parent.Err(); err != nil {
			return true, err
		}
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			return true, context.Canceled
		}
		if prev := m.listeners[local]; prev != nil {
			m.mu.Unlock()
			reuse, err := prev.reuse(parent, spec, local, probe)
			if err != nil || reuse {
				return true, err
			}
			continue
		}
		if CanConnectLocalPort(local) {
			m.mu.Unlock()
			return false, nil
		}
		ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
		l := &desktopListener{spec: spec, cancel: cancel, done: make(chan struct{}), ready: make(chan struct{})}
		m.listeners[local] = l
		m.mu.Unlock()
		return true, m.start(ctx, parent, l, local, remote, probe)
	}
}

func (m *listenerSet) start(ctx, parent context.Context, l *desktopListener, local, remote int, probe func(int) bool) error {
	cancel := l.cancel
	spec := l.spec
	finish := func() { cancel(); m.mu.Lock(); delete(m.listeners, local); close(l.done); m.mu.Unlock() }
	stop := context.AfterFunc(parent, cancel)
	session, err := m.open(ctx, spec, local, remote)
	if err != nil {
		finish()
		close(l.ready)
		stop()
		return err
	}
	go func() {
		if err := <-session.Done; err != nil && ctx.Err() == nil {
			log.Printf("desktop forward on %d ended: %v", local, err)
		}
		session.Stop()
		finish()
	}()
	defer close(l.ready)
	defer stop()
	return waitForDesktopListener(ctx, parent, l, local, probe, stop)
}

func waitForDesktopListener(ctx, parent context.Context, l *desktopListener, local int, probe func(int) bool, stop func() bool) error {
	cancel := l.cancel
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	for {
		if probe(local) && stop() && parent.Err() == nil && ctx.Err() == nil {
			return nil
		}
		select {
		case <-parent.Done():
			cancel()
			return parent.Err()
		case <-l.done:
			return fmt.Errorf("desktop forward on %d exited before becoming reachable", local)
		case <-timer.C:
			cancel()
			stop()
			return fmt.Errorf("desktop forward on %d did not become reachable", local)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func loopbackTarget(spec kubectlPortForwardArgv) bool {
	return spec.Namespace != "" && spec.Address == "127.0.0.1"
}

func (prev *desktopListener) reuse(parent context.Context, spec kubectlPortForwardArgv, local int, probe func(int) bool) (bool, error) {
	select {
	case <-parent.Done():
		return false, parent.Err()
	case <-prev.ready:
	}
	if parent.Err() != nil {
		return false, parent.Err()
	}
	if prev.spec == spec && probe(local) {
		return true, nil
	}
	prev.cancel()
	select {
	case <-parent.Done():
		return false, parent.Err()
	case <-prev.done:
		return false, nil
	}
}
