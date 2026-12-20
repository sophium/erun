package main

import (
	"context"
	"log"
	"sync"
	"time"
)

// Reconnects also run from background refreshes with no request deadline.
// Keep their cancellation independent of the Wails window context.
type desktopProbes struct {
	mu     sync.Mutex
	closed bool
	active map[context.Context]context.CancelFunc
	wg     sync.WaitGroup
}

func (p *desktopProbes) begin(parent context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		cancel()
		return ctx, func() {}
	}
	if p.active == nil {
		p.active = make(map[context.Context]context.CancelFunc)
	}
	p.active[ctx] = cancel
	p.wg.Add(1)
	return ctx, func() {
		cancel()
		p.mu.Lock()
		delete(p.active, ctx)
		p.mu.Unlock()
		p.wg.Done()
	}
}

func (p *desktopProbes) cancel() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.closed = true
	for _, cancel := range p.active {
		cancel()
	}
	p.mu.Unlock()
}

func (p *desktopProbes) shutdown() {
	if p == nil {
		return
	}
	p.cancel()
	done := make(chan struct{})
	go func() { p.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		log.Print("erun-app: timed out draining environment probes on shutdown")
	}
}
