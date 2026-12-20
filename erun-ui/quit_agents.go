package main

import (
	"context"
	"log"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Closing the attach PTY alone leaves the Claude worker and its supervisor
// running. Stop by exact agent ID after terminal reconnects have ended.
func (a *App) stopAttachedAgents() {
	ids := a.orchestrator.AttachedAgentIDs()
	if len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() {
			if err := a.deps.claudeAgents.Stop(ctx, id); err != nil {
				log.Printf("erun-app: stop Claude agent %s on quit: %v", id, err)
			}
		})
	}
	wg.Wait()
	if cli, ok := a.deps.claudeAgents.(execClaudeAgentCLI); ok && runtime.GOOS == "darwin" {
		cli.waitForIdleExit(ctx)
	}
}

// macOS keeps the Dock tile active until the last process in the app's
// coalition exits. Allow the transient supervisor its idle grace period.
// Never send a daemon-wide stop: other clients may be using it.
func (cli execClaudeAgentCLI) waitForIdleExit(ctx context.Context) {
	// Stop acknowledges a request before the worker has actually exited.
	settleUntil := time.Now().Add(2 * time.Second)
	for ctx.Err() == nil {
		out, err := cli.run(ctx, "", "daemon", "status")
		if err != nil || !strings.Contains(string(out), "transient") {
			return
		}
		if time.Now().After(settleUntil) && !strings.Contains(string(out), "nothing holding this daemon open") {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}
