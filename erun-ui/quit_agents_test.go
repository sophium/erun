package main

import (
	"context"
	"testing"

	orchestratorsvc "github.com/sophium/erun/erun-ui/internal/orchestrator"
)

func TestQuitStopsOnlyAttachedAgentsAndPreservesReopen(t *testing.T) {
	app, path, _ := openStateTestApp(t)
	agents := newFakeClaudeAgents(orchestratorsvc.ClaudeAgent{ID: "external", Name: "external", Kind: "background", PID: 42})
	app.deps.claudeAgents = agents
	id := createAndStartOrchestrator(t, app)
	app.shutdown(context.Background())
	got, _ := agents.List()
	if len(got) != 2 || got[0].PID != 42 || got[1].PID != 0 || len(agents.stops) != 1 || agents.stops[0] != got[1].ID {
		t.Fatalf("quit must stop only the attached worker: %+v stops=%v", got, agents.stops)
	}
	if open := orchestratorsvc.ReadOpenOrchestrators(path); len(open) != 1 || open[0].OrchestratorID != id {
		t.Fatalf("quit lost reopen state: %v", open)
	}
}

func TestRestartHandsOffAttachedAgents(t *testing.T) {
	app, _, _ := openStateTestApp(t)
	agents := newFakeClaudeAgents()
	app.deps.claudeAgents = agents
	app.deps.relaunchApp = func() error { return nil }
	app.deps.quitApp = func() {}
	id := createAndStartOrchestrator(t, app)
	if err := app.RestartApp(id); err != nil {
		t.Fatal(err)
	}
	app.shutdown(context.Background())
	if len(agents.stops) != 0 {
		t.Fatalf("restart interrupted agents: %v", agents.stops)
	}
}
