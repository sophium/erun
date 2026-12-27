package main

import (
	"context"
	"errors"
	"testing"
)

func TestClaudeSupervisorStartsOutsideDesktopBeforeAttach(t *testing.T) {
	checks, starts := 0, 0
	err := ensureSupervisor(t.Context(), func() ([]byte, error) {
		checks++
		switch checks {
		case 1:
			return []byte("not running\n"), errors.New("exit status 1")
		case 2:
			return []byte("pid: 123\n  control.sock: unreachable"), nil
		default:
			return []byte("pid: 123\n  control.sock: reachable"), nil
		}
	}, func() error { starts++; return nil })
	if err != nil || checks != 3 || starts != 1 {
		t.Fatalf("checks=%d starts=%d err=%v", checks, starts, err)
	}
}

func TestClaudeSupervisorReusesExistingService(t *testing.T) {
	err := ensureSupervisor(t.Context(), func() ([]byte, error) { return []byte("control.sock: reachable"), nil }, func() error { t.Fatal("duplicate supervisor"); return nil })
	if err != nil {
		t.Fatal(err)
	}
}

func TestClaudeSupervisorDoesNotFallBackToDesktopOnFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	failure := errors.New("launchd denied")
	err := ensureSupervisor(ctx, func() ([]byte, error) { return []byte("not running"), errors.New("exit status 1") }, func() error { cancel(); return failure })
	if !errors.Is(err, failure) || !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}
