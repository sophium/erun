package orchestrator

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/infra/activity/records"
	"github.com/sophium/erun/erun-common/primitive/open/appsession"
)

// emcp runs inside the environment's pod, so pushing a nudge is a local dtach exec.

// WhipEnvironmentAgentSessionID is the dtach session the "AI" tab reattaches to.
const WhipEnvironmentAgentSessionID = "ai"

// WhipCommandRunner probes a socket when input is nil. Non-nil data goes
// only to the attach process's stdin, never to its command line.
type WhipCommandRunner func(socket string, input []byte) ([]byte, error)

func RunWhipCommand(socket string, input []byte) ([]byte, error) {
	if input == nil {
		log.Printf("trace: pgrep -x dtach (socket and child checks via /proc)")
		return whipMasterPID("/proc", socket)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	args := []string{"-a", socket, "-r", "none"}
	log.Printf("trace: %s (stdin redacted)", core.CommandPreview("", "dtach", args))
	cmd := core.CommandContext(ctx, "dtach", args...)
	cmd.Stdin = bytes.NewReader(input)
	cmd.WaitDelay = time.Second
	return cmd.CombinedOutput()
}

// A transient dtach client also names the socket. Only the master has a
// live non-dtach child. Read the parent field after the final ')' because
// a Linux process name can itself contain spaces and parentheses.
func whipMasterPID(root, socket string) ([]byte, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	masters := map[string]bool{}
	parents := map[string]bool{}
	for _, e := range entries {
		pid := e.Name()
		if _, err := strconv.Atoi(pid); err != nil || !e.IsDir() {
			continue
		}
		recordWhipProcess(root, pid, socket, masters, parents)
	}
	for pid := range masters {
		if parents[pid] {
			return []byte(pid), nil
		}
	}
	return nil, nil
}

var whipNudgeSleep = time.Sleep

func environmentWhipSessionAlive(runner WhipCommandRunner, tenant, environment string) (bool, error) {
	socket := appsession.RemoteAppSessionSocketPath(tenant, environment, WhipEnvironmentAgentSessionID)
	out, err := runner(socket, nil)
	if err != nil {
		return false, fmt.Errorf("whip: probing environment session liveness: %w", err)
	}
	return strings.TrimSpace(string(out)) != "", nil
}

// Keep the two writes separate so the PTY cannot coalesce text and submit.
func pushEnvironmentWhipNudge(runner WhipCommandRunner, tenant, environment, text string, settle time.Duration) error {
	socket := appsession.RemoteAppSessionSocketPath(tenant, environment, WhipEnvironmentAgentSessionID)
	if _, err := runner(socket, []byte(text)); err != nil {
		return fmt.Errorf("whip: writing nudge text: %w", err)
	}
	whipNudgeSleep(settle)
	if _, err := runner(socket, []byte{'\r'}); err != nil {
		return fmt.Errorf("whip: submitting nudge with carriage return: %w", err)
	}
	return nil
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// whipEnvironmentState is the agent's nudge bookkeeping, persisted to survive an emcp restart.
type whipEnvironmentState struct {
	NudgeCount      int   `json:"nudgeCount"`
	Capped          bool  `json:"capped"`
	LastNudgeAtUnix int64 `json:"lastNudgeAtUnix,omitempty"`
}

func whipEnvironmentStatePath(tenant, environment string) (string, error) {
	return config.ResolveCacheFilePath(filepath.Join("erun", "whip", core.SanitizeForFilename(tenant), core.SanitizeForFilename(environment), "state.json"))
}

func loadWhipEnvironmentState(tenant, environment string) (whipEnvironmentState, bool) {
	path, err := whipEnvironmentStatePath(tenant, environment)
	if err != nil {
		return whipEnvironmentState{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return whipEnvironmentState{}, false
	}
	var state whipEnvironmentState
	if err := json.Unmarshal(data, &state); err != nil {
		return whipEnvironmentState{}, false
	}
	return state, true
}

func saveWhipEnvironmentState(tenant, environment string, state whipEnvironmentState) error {
	path, err := whipEnvironmentStatePath(tenant, environment)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// latestEnvironmentAgentActivity reuses the idle machinery's AI activity markers for rearming.
func latestEnvironmentAgentActivity(tenant, environment string) time.Time {
	activity, err := records.LoadEnvironmentActivity(tenant, environment)
	if err != nil {
		return time.Time{}
	}
	var latest time.Time
	for _, kind := range []string{config.ActivityKindCodex, records.ActivityKindProcess} {
		if snapshot, ok := activity[kind]; ok && snapshot.LastActivity.After(latest) {
			latest = snapshot.LastActivity
		}
	}
	return latest
}

// RunLocalEnvironmentWhip is the "whip" MCP tool's local pass. Only explicit calls exist
// today, so LastActiveAt never gates a decision.
func RunLocalEnvironmentWhip(now time.Time, runner WhipCommandRunner, tenant, environment string, cfg WhipConfig, explicit, dryRun bool) (model.WhipResult, error) {
	id := tenant + "/" + environment
	alive, err := environmentWhipSessionAlive(runner, tenant, environment)
	if err != nil {
		return model.WhipResult{}, err
	}

	state, _ := loadWhipEnvironmentState(tenant, environment)
	lastActive := latestEnvironmentAgentActivity(tenant, environment)
	if lastActive.After(time.Unix(state.LastNudgeAtUnix, 0)) {
		state.NudgeCount = 0
		state.Capped = false
	}

	candidate := model.WhipCandidate{
		Kind:         model.WhipTargetEnvironment,
		ID:           id,
		Name:         id,
		Reachable:    true,
		Alive:        alive,
		LastActiveAt: lastActive,
		NudgeCount:   state.NudgeCount,
		Capped:       state.Capped,
	}
	decision, reason := DecideWhip(candidate, now, cfg, explicit)
	result := model.WhipResult{Candidate: candidate, Decision: decision, Reason: reason}
	if dryRun {
		return result, nil
	}

	switch decision {
	case model.WhipDecisionNudge:
		if err := pushEnvironmentWhipNudge(runner, tenant, environment, cfg.Message, orchestratorPacingNudgeSettleDuration); err != nil {
			result.Error = err.Error()
		} else {
			result.Pushed = true
			state.NudgeCount++
			state.LastNudgeAtUnix = now.Unix()
			_ = saveWhipEnvironmentState(tenant, environment, state)
		}
	case model.WhipDecisionCap:
		state.Capped = true
		_ = saveWhipEnvironmentState(tenant, environment, state)
	case model.WhipDecisionNone:
	}
	return result, nil
}

// orchestratorPacingNudgeSettleDuration mirrors erun-ui's orchestratorPacingNudgeSettle.
const orchestratorPacingNudgeSettleDuration = 150 * time.Millisecond

func recordWhipProcess(root, pid, socket string, masters, parents map[string]bool) {
	dir := filepath.Join(root, pid)
	comm, err := os.ReadFile(filepath.Join(dir, "comm"))
	if err != nil {
		return
	}
	switch strings.TrimSpace(string(comm)) {
	case "":
		return
	case "dtach":
		args, err := os.ReadFile(filepath.Join(dir, "cmdline"))
		if err == nil && slices.Contains(strings.Split(string(args), "\x00"), socket) {
			masters[pid] = true
		}
	default:
		stat, err := os.ReadFile(filepath.Join(dir, "stat"))
		if err != nil {
			return
		}
		recordWhipParent(stat, parents)

	}
}

func recordWhipParent(stat []byte, parents map[string]bool) {
	if i := bytes.LastIndexByte(stat, ')'); i >= 0 {
		fields := strings.Fields(string(stat[i+1:]))
		if len(fields) >= 2 && fields[0] != "Z" {
			parents[fields[1]] = true
		}
	}
}
