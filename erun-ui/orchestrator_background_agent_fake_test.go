package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	orchestratorsvc "github.com/sophium/erun/erun-ui/internal/orchestrator"
)

func init() {
	newDefaultClaudeAgents = func() orchestratorsvc.AgentCLI { return newFakeClaudeAgents() }
	// Keep agent settings out of the developer's real HOME.
	home, err := os.MkdirTemp("", "erun-ui-test-home-")
	if err != nil {
		panic(err)
	}
	for _, key := range testHomeKeys {
		if value, ok := os.LookupEnv(key); ok {
			realHomeEnv = append(realHomeEnv, key+"="+value)
		}
		_ = os.Setenv(key, filepath.Join(home, key))
	}
}

var testHomeKeys = []string{"HOME", "USERPROFILE", "APPDATA", "XDG_CONFIG_HOME"}

// realHomeEnv is the developer's home before init replaced it, for a child go
// command that must reuse the real module and build caches.
var realHomeEnv []string

type fakeClaudeAgents struct {
	mu        sync.Mutex
	agents    []orchestratorsvc.ClaudeAgent
	creates   [][]string
	stops     []string
	removes   []string
	next      int
	createErr error
}

func newFakeClaudeAgents(agents ...orchestratorsvc.ClaudeAgent) *fakeClaudeAgents {
	return &fakeClaudeAgents{agents: agents}
}

func (f *fakeClaudeAgents) List() ([]orchestratorsvc.ClaudeAgent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]orchestratorsvc.ClaudeAgent(nil), f.agents...), nil
}

func (f *fakeClaudeAgents) Create(dir string, args []string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.creates = append(f.creates, append([]string(nil), args...))
	if f.createErr != nil {
		return "", f.createErr
	}
	f.next++
	id := fmt.Sprintf("%08x", 0xa0000000+f.next)
	agent := orchestratorsvc.ClaudeAgent{ID: id, PID: 1000 + f.next, Cwd: dir, Kind: "background", SessionID: id + "-0000-4000-8000-000000000000"}
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "-n":
			agent.Name = args[i+1]
		case "--resume":
			agent.SessionID = args[i+1]
		}
	}
	f.agents = append(f.agents, agent)
	return id, nil
}

func (f *fakeClaudeAgents) Stop(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops = append(f.stops, id)
	for i := range f.agents {
		if f.agents[i].ID == id {
			f.agents[i].PID = 0
			return nil
		}
	}
	return errors.New("no agent " + id)
}

func (f *fakeClaudeAgents) Remove(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removes = append(f.removes, id)
	kept := f.agents[:0]
	for _, agent := range f.agents {
		if agent.ID != id {
			kept = append(kept, agent)
		}
	}
	f.agents = kept
	return nil
}

func fakeAgentsOf(t *testing.T, app *App) *fakeClaudeAgents {
	t.Helper()
	fake, ok := app.deps.claudeAgents.(*fakeClaudeAgents)
	if !ok {
		t.Fatalf("expected the app to drive a fake Claude agent service, got %T", app.deps.claudeAgents)
	}
	return fake
}
