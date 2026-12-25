package portfwd

import (
	"context"
	"testing"
	"time"

	"github.com/sophium/erun/erun-common/infra/kube"
)

func TestDesktopListenerReuseAndQuit(t *testing.T) {
	starts := 0
	m := &listenerSet{listeners: map[int]*desktopListener{}}
	m.open = func(ctx context.Context, s kubectlPortForwardArgv, local, remote int) (*kube.LibraryPortForwardSession, error) {
		starts++
		done := make(chan error)
		go func() { <-ctx.Done(); close(done) }()
		return &kube.LibraryPortForwardSession{Done: done, Stop: func() {}}, nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	probe := func(int) bool { return true }
	for range 2 {
		parent, end := context.WithCancel(ctx)
		handled, err := m.ensure(parent, kubectlPortForwardArgv{}, 0, 8080, probe)
		end()
		if !handled || err != nil {
			t.Fatalf("ensure %v %v", handled, err)
		}
	}
	m.close()
	if starts != 1 || len(m.listeners) != 0 {
		t.Fatalf("%d starts, %d still active", starts, len(m.listeners))
	}
	if _, err := m.ensure(ctx, kubectlPortForwardArgv{}, 0, 8080, probe); err == nil {
		t.Fatal("listener started after quit")
	}
}
