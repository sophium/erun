package orchestrator

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/model"
)

func TestEnvironmentWhipSessionAliveReadsMasterPID(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	root := t.TempDir()
	write := func(pid, comm, cmdline, stat string) {
		dir := filepath.Join(root, pid)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for name, data := range map[string]string{"comm": comm, "cmdline": cmdline, "stat": stat} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	write("42", "dtach\n", "dtach\x00-n\x00/sock\x00", "")
	write("43", "dtach\n", "dtach\x00-a\x00/sock\x00", "43 (dtach) S 42")
	write("44", "agent", "", "44 (a ) b) Z 42")
	if pid, err := whipMasterPID(root, "/sock"); err != nil || len(pid) > 0 {
		t.Fatal(pid, err)
	}
	write("44", "agent", "", "44 (a ) b) S 42")
	if pid, err := whipMasterPID(root, "/sock"); err != nil || string(pid) != "42" {
		t.Fatal(pid, err)
	}
	if pid, err := whipMasterPID(root, "/soc"); err != nil || len(pid) > 0 {
		t.Fatal(pid, err)
	}
}

func TestEnvironmentWhipSessionAliveFalseWhenNoMaster(t *testing.T) {
	alive, err := environmentWhipSessionAlive(func(socket string, input []byte) ([]byte, error) {
		return []byte("\n"), nil
	}, "acme", "dev")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if alive {
		t.Fatalf("expected alive=false when the probe reports no master pid")
	}
}

// TestPushEnvironmentWhipNudgeSettleOrder: text and CR must be two writes spaced by the settle,
// never coalesced.
func TestPushEnvironmentWhipNudgeSettleOrder(t *testing.T) {
	var calls []string
	runner := func(socket string, input []byte) ([]byte, error) {
		calls = append(calls, string(input))
		return nil, nil
	}
	settled := false
	origSleep := whipNudgeSleep
	whipNudgeSleep = func(d time.Duration) { settled = true }
	defer func() { whipNudgeSleep = origSleep }()

	err := pushEnvironmentWhipNudge(runner, "acme", "dev", "keep going", time.Millisecond)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("expected exactly two writes (text, then CR), got %d: %v", len(calls), calls)
	}
	first := calls[0]
	second := calls[1]
	if !strings.Contains(first, "keep going") {
		t.Fatalf("first write must carry the message text, got %q", first)
	}
	if second != "\r" {
		t.Fatalf("second write must be the bare carriage return, not the message again: %q", second)
	}
	if !settled {
		t.Fatalf("expected the settle sleep to run between the two writes")
	}
}

func TestRunLocalEnvironmentWhipDryRunPushesNothing(t *testing.T) {
	isolateActivityCache(t)
	cfg := ResolveWhipConfig(nil)
	runner := func(socket string, input []byte) ([]byte, error) { return []byte("4242\n"), nil }
	result, err := RunLocalEnvironmentWhip(time.Now(), runner, "acme", "dev", cfg, true, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Decision != model.WhipDecisionNudge {
		t.Fatalf("expected a live, explicit call to decide nudge, got %v/%v", result.Decision, result.Reason)
	}
	if result.Pushed {
		t.Fatalf("dry-run must not push")
	}
}

func TestRunLocalEnvironmentWhipPushesAndPersistsCount(t *testing.T) {
	isolateActivityCache(t)
	cfg := ResolveWhipConfig(nil)
	whipNudgeSleep = func(time.Duration) {}
	runner := func(socket string, input []byte) ([]byte, error) { return []byte("4242\n"), nil }

	first, err := RunLocalEnvironmentWhip(time.Now(), runner, "acme", "dev", cfg, true, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !first.Pushed {
		t.Fatalf("expected the first explicit call to push, got decision=%v reason=%v", first.Decision, first.Reason)
	}

	state, ok := loadWhipEnvironmentState("acme", "dev")
	if !ok || state.NudgeCount != 1 {
		t.Fatalf("expected persisted nudge count 1, got ok=%v state=%+v", ok, state)
	}
}

func TestRunLocalEnvironmentWhipCapsAfterMaxNudges(t *testing.T) {
	isolateActivityCache(t)
	maxNudges := 1
	cfg := ResolveWhipConfig(&config.WhipConfigOverride{MaxNudges: &maxNudges})
	whipNudgeSleep = func(time.Duration) {}
	runner := func(socket string, input []byte) ([]byte, error) { return []byte("4242\n"), nil }

	if _, err := RunLocalEnvironmentWhip(time.Now(), runner, "acme", "dev", cfg, true, false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	second, err := RunLocalEnvironmentWhip(time.Now(), runner, "acme", "dev", cfg, true, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if second.Decision != model.WhipDecisionCap || second.Reason != model.WhipReasonCapCrossed {
		t.Fatalf("expected the second call to cross the cap, got decision=%v reason=%v", second.Decision, second.Reason)
	}
	third, err := RunLocalEnvironmentWhip(time.Now(), runner, "acme", "dev", cfg, true, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if third.Decision != model.WhipDecisionNone || third.Reason != model.WhipReasonAlreadyCapped {
		t.Fatalf("expected the third call to stay capped, got decision=%v reason=%v", third.Decision, third.Reason)
	}
}

func TestRunLocalEnvironmentWhipNotAliveWhenNoMaster(t *testing.T) {
	isolateActivityCache(t)
	cfg := ResolveWhipConfig(nil)
	runner := func(socket string, input []byte) ([]byte, error) { return []byte("\n"), nil }
	result, err := RunLocalEnvironmentWhip(time.Now(), runner, "acme", "dev", cfg, true, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Decision != model.WhipDecisionNone || result.Reason != model.WhipReasonNotAlive {
		t.Fatalf("expected none/not-alive, got %v/%v", result.Decision, result.Reason)
	}
}

// TestWhipEnvironmentStatePathDoesNotCreateDirectory: resolving the state path runs before the
// dry-run check, so it must not create the directory.
func TestWhipEnvironmentStatePathDoesNotCreateDirectory(t *testing.T) {
	isolateActivityCache(t)
	path, err := whipEnvironmentStatePath("acme", "dev")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, statErr := os.Stat(filepath.Dir(path)); !os.IsNotExist(statErr) {
		t.Fatalf("resolving the whip state path must not create its directory, got err=%v", statErr)
	}
}

func TestWhipAttachUsesOnlyStdin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	dir := t.TempDir()
	stub := filepath.Join(dir, "dtach")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n/bin/cat\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ERUN_DTACH_BIN", stub)
	t.Setenv("PATH", dir)
	for _, input := range []string{"text '$() ;\nnext", "\r"} {
		out, err := RunWhipCommand("/a socket", []byte(input))
		if err != nil || string(out) != "-a\n/a socket\n-r\nnone\n"+input {
			t.Fatalf("out=%q err=%v", out, err)
		}
	}
}
