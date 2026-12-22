package podruntime

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/infra/activity/idlestop"
)

// CheckActivityStop advances the idle policy and emits the same decision for
// CLI callers and PID 1. Only a Fire decision returns a nil error.
func CheckActivityStop(status model.EnvironmentIdleStatus, tenant, environment, cloudContextName string, stdout io.Writer) (model.EnvironmentStopPending, error) {
	result, err := idlestop.MaybeArmOrFireIdleStop(model.MaybeArmOrFireIdleStopParams{
		Tenant:           tenant,
		Environment:      environment,
		Status:           status,
		CloudContextName: cloudContextName,
		ReasonSummary:    idlestop.IdleStopReasonSummary(status),
		Now:              time.Now(),
	})
	if err != nil {
		return model.EnvironmentStopPending{}, err
	}
	if stdout != nil {
		if err := emitStopReadyJSON(stdout, status, result); err != nil {
			return model.EnvironmentStopPending{}, err
		}
	}
	return result.State, stopReadyExitForAction(status, result)
}

// On Fire the pending file is already cleared, so this payload is how record-stop recovers it.
func emitStopReadyJSON(stdout io.Writer, status model.EnvironmentIdleStatus, result model.MaybeArmOrFireIdleStopResult) error {
	payload := StopReadyJSON{
		StopEligible:     status.StopEligible,
		BlockedReason:    strings.TrimSpace(status.StopBlockedReason),
		Action:           result.Action,
		SecondsRemaining: result.SecondsRemaining,
		GraceSeconds:     status.GracePeriodSeconds,
		ReasonSummary:    idlestop.IdleStopReasonSummary(status),
	}
	if !result.State.Since.IsZero() {
		payload.PendingSince = result.State.Since.UTC().Format(time.RFC3339)
	}
	if result.Action == idlestop.IdleStopActionFire {
		state := result.State
		payload.PendingState = &state
	}
	encoder := json.NewEncoder(stdout)
	return encoder.Encode(payload)
}

func stopReadyExitForAction(status model.EnvironmentIdleStatus, result model.MaybeArmOrFireIdleStopResult) error {
	switch result.Action {
	case idlestop.IdleStopActionFire:
		return nil
	case idlestop.IdleStopActionArm:
		return fmt.Errorf("auto-stop armed: %d seconds of grace before forced stop", result.SecondsRemaining)
	case idlestop.IdleStopActionWait:
		return fmt.Errorf("auto-stop pending: %d seconds remaining in grace", result.SecondsRemaining)
	default:
		if strings.TrimSpace(status.StopBlockedReason) != "" {
			return fmt.Errorf("environment is not stop eligible: %s", status.StopBlockedReason)
		}
		return fmt.Errorf("environment is not idle")
	}
}

// StopReadyJSON preserves the record-stop --state-stdin wire format.
type StopReadyJSON struct {
	StopEligible     bool                          `json:"stopEligible"`
	BlockedReason    string                        `json:"blockedReason,omitempty"`
	Action           string                        `json:"action"`
	PendingSince     string                        `json:"pendingSince,omitempty"`
	SecondsRemaining int64                         `json:"secondsRemaining"`
	GraceSeconds     int64                         `json:"graceSeconds"`
	ReasonSummary    string                        `json:"reasonSummary,omitempty"`
	PendingState     *model.EnvironmentStopPending `json:"pendingState,omitempty"`
}

// BuildStopHistoryEntry preserves the policy and markers from the armed state.
func BuildStopHistoryEntry(now time.Time, source, reason, cloudContextName string, pending model.EnvironmentStopPending, havePending bool) model.EnvironmentStopHistoryEntry {
	entry := model.EnvironmentStopHistoryEntry{
		StoppedAt:        now,
		Source:           source,
		Reason:           strings.TrimSpace(reason),
		CloudContextName: strings.TrimSpace(cloudContextName),
	}
	if !havePending {
		return entry
	}
	entry.GraceSeconds = pending.GraceSeconds
	entry.ArmedAt = pending.Since
	entry.Policy = pending.Policy
	if entry.Reason == "" {
		entry.Reason = pending.ReasonSummary
	}
	if entry.CloudContextName == "" {
		entry.CloudContextName = pending.CloudContextName
	}
	for _, marker := range pending.Markers {
		entry.Markers = append(entry.Markers, model.EnvironmentStopHistoryMarker{
			Name:           marker.Name,
			Idle:           marker.Idle,
			Reason:         marker.Reason,
			SecondsIdleFor: secondsIdleForMarker(marker, pending.Since),
		})
	}
	return entry
}

func secondsIdleForMarker(marker model.EnvironmentIdleMarker, since time.Time) int64 {
	if marker.LastActivity.IsZero() {
		return 0
	}
	delta := int64(since.Sub(marker.LastActivity).Seconds())
	if delta < 0 {
		return 0
	}
	return delta
}
