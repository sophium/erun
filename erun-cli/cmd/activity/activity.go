package activity

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/sophium/erun/cmd/shared/clicmd"
	"github.com/sophium/erun/cmd/shared/envscope"
	"github.com/sophium/erun/cmd/shared/textfmt"
	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/command/podruntime"
	"github.com/sophium/erun/erun-common/infra/activity/idlestatus"
	"github.com/sophium/erun/erun-common/infra/activity/idlestop"
	"github.com/sophium/erun/erun-common/infra/activity/records"
	"github.com/spf13/cobra"
)

func NewActivityCmd(store config.OpenStore, resolveOpen envscope.OpenResolver) *cobra.Command {
	cmd := &cobra.Command{
		Use:           "activity",
		Short:         "Record and inspect environment activity",
		SilenceErrors: true,
		SilenceUsage:  true,
		Hidden:        true,
	}
	cmd.AddCommand(
		newActivityTouchCmd(),
		newActivityLeaseCmd(resolveOpen),
		newActivitySampleCmd(),
		newActivityStatusCmd(store),
		newActivityStopReadyCmd(store),
		newActivityCancelStopPendingCmd(),
		newActivityRecordStopCmd(),
		newActivitySSHProxyCmd(),
		newActivityAISessionCmd(),
	)
	return cmd
}

func newActivityTouchCmd() *cobra.Command {
	var tenant string
	var environment string
	var kind string
	var seen bool
	var bytes int64
	var clientAddress string
	var clientBytes int64
	cmd := &cobra.Command{
		Use:  "touch",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			params := model.EnvironmentActivityParams{
				Tenant:      tenant,
				Environment: environment,
				Kind:        kind,
				Seen:        seen,
				Bytes:       bytes,
			}
			if strings.TrimSpace(clientAddress) != "" {
				params.ClientUpdates = []model.EnvironmentActivityClientUpdate{
					{Address: clientAddress, Bytes: clientBytes},
				}
			}
			return records.RecordEnvironmentActivity(params)
		},
	}
	addActivityTargetFlags(cmd, &tenant, &environment)
	cmd.Flags().StringVar(&kind, "kind", "", "Activity kind")
	cmd.Flags().BoolVar(&seen, "seen", false, "Record process heartbeat without user activity")
	cmd.Flags().Int64Var(&bytes, "bytes", 0, "Traffic bytes observed since the previous sample")
	cmd.Flags().StringVar(&clientAddress, "client-address", "", "Remote address whose bytes to attribute (SSH proxy testing)")
	cmd.Flags().Int64Var(&clientBytes, "client-bytes", 0, "Bytes attributed to --client-address since the previous sample")
	return cmd
}

func newActivityStatusCmd(store config.OpenStore) *cobra.Command {
	var tenant string
	var environment string
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:  "status",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			status, err := resolveActivityStatus(store, tenant, environment)
			if err != nil {
				return err
			}
			commandCtx := clicmd.CommandContext(cmd)
			if clicmd.CommandWantsJSON(commandCtx, jsonOutput) {
				encoder := json.NewEncoder(commandCtx.Stdout)
				encoder.SetIndent("", "  ")
				return encoder.Encode(status)
			}
			return writeActivityStatus(clicmd.CommandContext(cmd), status)
		},
	}
	addActivityTargetFlags(cmd, &tenant, &environment)
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Write JSON output (alias for --output json)")
	return cmd
}

// newActivityStopReadyCmd exits 0 only on Fire; startRuntimeEnvironmentMonitor stops the
// instance on that exit code.
func newActivityStopReadyCmd(store config.OpenStore) *cobra.Command {
	var tenant string
	var environment string
	var jsonOutput bool
	var cloudContextName string
	cmd := &cobra.Command{
		Use:  "stop-ready",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runActivityStopReady(cmd, store, tenant, environment, cloudContextName, jsonOutput)
		},
	}
	addActivityTargetFlags(cmd, &tenant, &environment)
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Write a JSON summary of the stop decision to stdout regardless of exit code (alias for --output json)")
	cmd.Flags().StringVar(&cloudContextName, "cloud-context", "", "Cloud context name to record on the pending entry (informational)")
	return cmd
}

func runActivityStopReady(cmd *cobra.Command, store config.OpenStore, tenant, environment, cloudContextName string, jsonOutput bool) error {
	status, err := resolveActivityStatus(store, tenant, environment)
	if err != nil {
		return err
	}
	var out io.Writer
	if clicmd.CommandWantsJSON(clicmd.CommandContext(cmd), jsonOutput) {
		out = clicmd.CommandContext(cmd).Stdout
	}
	_, err = podruntime.CheckActivityStop(status, tenant, environment, cloudContextName, out)
	return err
}

// newActivityCancelStopPendingCmd is idempotent: a missing pending file is not an error.
func newActivityCancelStopPendingCmd() *cobra.Command {
	var tenant string
	var environment string
	cmd := &cobra.Command{
		Use:  "cancel-stop-pending",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			tenant = strings.TrimSpace(tenant)
			environment = strings.TrimSpace(environment)
			if err := validateActivityTarget(tenant, environment); err != nil {
				return err
			}
			return idlestop.ClearEnvironmentStopPending(tenant, environment)
		},
	}
	addActivityTargetFlags(cmd, &tenant, &environment)
	return cmd
}

// newActivityRecordStopCmd appends a stop entry; --source distinguishes pod-monitor
// from host-manual.
func newActivityRecordStopCmd() *cobra.Command {
	var tenant string
	var environment string
	var reason string
	var cloudContextName string
	var source string
	var stateStdin bool
	cmd := &cobra.Command{
		Use:  "record-stop",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runActivityRecordStop(cmd, tenant, environment, reason, cloudContextName, source, stateStdin)
		},
	}
	addActivityTargetFlags(cmd, &tenant, &environment)
	cmd.Flags().StringVar(&reason, "reason", "", "Reason summary to record (defaults to the pending entry's reason)")
	cmd.Flags().StringVar(&cloudContextName, "cloud-context", "", "Cloud context name to record (defaults to the pending entry's value)")
	cmd.Flags().StringVar(&source, "source", "", "Where the stop originated: 'pod-monitor' (in-pod idle loop) or 'host-manual' (desktop Stop button)")
	cmd.Flags().BoolVar(&stateStdin, "state-stdin", false, "Read a stop-ready --json blob from stdin to recover the per-marker breakdown the in-pod monitor just consumed")
	return cmd
}

func runActivityRecordStop(cmd *cobra.Command, tenant, environment, reason, cloudContextName, source string, stateStdin bool) error {
	tenant = strings.TrimSpace(tenant)
	environment = strings.TrimSpace(environment)
	if err := validateActivityTarget(tenant, environment); err != nil {
		return err
	}
	source = normalizeStopHistorySource(source)
	pending, havePending, err := loadPendingForRecord(clicmd.CommandContext(cmd).Stdin, stateStdin, tenant, environment)
	if err != nil {
		return err
	}
	entry := podruntime.BuildStopHistoryEntry(time.Now().UTC(), source, reason, cloudContextName, pending, havePending)
	if err := idlestop.AppendStopHistoryEntry(tenant, environment, entry); err != nil {
		return err
	}
	// Cleared after persisting so the next stop-ready arms a fresh grace window.
	return idlestop.ClearEnvironmentStopPending(tenant, environment)
}

// Stdin wins because Fire clears the pending file; ok=false is normal for a manual stop.
func loadPendingForRecord(stdin io.Reader, stateStdin bool, tenant, environment string) (model.EnvironmentStopPending, bool, error) {
	if stateStdin {
		body, err := io.ReadAll(stdin)
		if err != nil {
			return model.EnvironmentStopPending{}, false, fmt.Errorf("read --state-stdin: %w", err)
		}
		if len(strings.TrimSpace(string(body))) == 0 {
			return model.EnvironmentStopPending{}, false, nil
		}
		var payload podruntime.StopReadyJSON
		if err := json.Unmarshal(body, &payload); err != nil {
			return model.EnvironmentStopPending{}, false, fmt.Errorf("parse --state-stdin: %w", err)
		}
		if payload.PendingState == nil {
			return model.EnvironmentStopPending{}, false, nil
		}
		return *payload.PendingState, true, nil
	}
	pending, ok, err := idlestop.LoadEnvironmentStopPending(tenant, environment)
	if err != nil {
		return model.EnvironmentStopPending{}, false, err
	}
	return pending, ok, nil
}

// Unknown values coerce to empty so older runtime images still append.
func normalizeStopHistorySource(source string) string {
	source = strings.TrimSpace(source)
	switch source {
	case idlestop.StopHistorySourcePodMonitor, idlestop.StopHistorySourceHostManual:
		return source
	default:
		return ""
	}
}

func addActivityTargetFlags(cmd *cobra.Command, tenant, environment *string) {
	cmd.Flags().StringVar(tenant, "tenant", "", "Tenant")
	cmd.Flags().StringVar(environment, "environment", "", "Environment")
}

func resolveActivityStatus(store config.OpenStore, tenant, environment string) (model.EnvironmentIdleStatus, error) {
	tenant = strings.TrimSpace(tenant)
	environment = strings.TrimSpace(environment)
	if err := validateActivityTarget(tenant, environment); err != nil {
		return model.EnvironmentIdleStatus{}, err
	}
	return idlestatus.ResolveStoredEnvironmentIdleStatus(store, tenant, environment, time.Now())
}

func writeActivityStatus(ctx core.Context, status model.EnvironmentIdleStatus) error {
	if err := textfmt.WriteLabeledValue(ctx, "stop eligible", textfmt.EnabledDisabledLabel(status.StopEligible)); err != nil {
		return err
	}
	if strings.TrimSpace(status.StopBlockedReason) != "" {
		if err := textfmt.WriteLabeledValue(ctx, "stop blocked", status.StopBlockedReason); err != nil {
			return err
		}
	}
	for _, marker := range status.Markers {
		value := "active"
		if marker.Idle {
			value = "idle"
		}
		if strings.TrimSpace(marker.Reason) != "" {
			value += " (" + marker.Reason + ")"
		}
		if err := textfmt.WriteLabeledValue(ctx, marker.Name, value); err != nil {
			return err
		}
	}
	return nil
}
