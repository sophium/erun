package main

import (
	"context"
	"log"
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
	// The transient supervisor belongs to launchd or another client.
	// Its idle timer must never hold up desktop shutdown.
}
