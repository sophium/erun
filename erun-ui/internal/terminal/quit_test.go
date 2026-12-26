package terminal

import (
	"context"
	"errors"
	"testing"
	"time"
)

type stalledQuitPTY struct {
	PTY
	started  chan struct{}
	release  chan struct{}
	finished chan struct{}
}

func (p *stalledQuitPTY) Close() error {
	close(p.started)
	<-p.release
	close(p.finished)
	return nil
}

func TestQuitBoundsStalledTerminal(t *testing.T) {
	s := newTestService(Deps{})
	slow := &stalledQuitPTY{started: make(chan struct{}), release: make(chan struct{}), finished: make(chan struct{})}
	fast := &stalledQuitPTY{started: make(chan struct{}), release: make(chan struct{}), finished: make(chan struct{})}
	close(fast.release)
	defer close(slow.release)
	managedWithSession(s, slow, 1)
	managedWithSession(s, fast, 2)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- s.CloseAll(ctx) }()
	for _, signal := range []chan struct{}{slow.started, fast.finished} {
		select {
		case <-signal:
		case <-time.After(3 * time.Second):
			t.Fatal("one blocked wait prevented another terminal from closing")
		}
	}
	detached := make(chan int, 1)
	go func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		detached <- len(s.sessions)
	}()
	select {
	case remaining := <-detached:
		if remaining != 0 {
			t.Fatal("terminal registrations remain")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("terminal registry locked during wait")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("quit did not honor cancellation")
	}
}
