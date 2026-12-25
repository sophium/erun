package portfwd

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/config/localports"
	"github.com/sophium/erun/erun-common/base/config/runtimetarget"
	"github.com/sophium/erun/erun-common/base/core"
)

func NewMCPForwarder() MCPForwarder {
	return func(ctx core.Context, result config.OpenResult) error {
		_, err := ensureMCPPortForward(ctx, result)
		return err
	}
}

func ensureMCPPortForward(ctx core.Context, result config.OpenResult) (int, error) {
	localPort := localports.MCPPortForResult(result)
	statePath, err := McpPortForwardStatePath(result.Tenant, result.Environment, ctx.DryRun)
	if err != nil {
		return 0, err
	}
	state, _ := LoadMCPPortForwardState(statePath)
	expectedState := McpPortForwardState{
		Tenant:            result.Tenant,
		Environment:       result.Environment,
		KubernetesContext: strings.TrimSpace(result.EnvConfig.KubernetesContext),
		Namespace:         runtimetarget.KubernetesNamespaceName(result.Tenant, result.Environment),
		LocalPort:         localPort,
	}

	if ctx.DryRun {
		args := kubectlMCPPortForwardArgs(result, localPort)
		if previewed, port := PreviewAdoptOrConflict(ctx, "mcp", localPort, args, CanReachLocalMCPEndpoint); previewed {
			return port, nil
		}
		PreviewClearRecordedPortForward(ctx, "mcp", StateMatchesMCPTarget(state, expectedState), state.ProcessID, localPort)
		PreviewSweepDeadPortForwardsMatching(ctx, "mcp", args, localPort)
		ctx.TraceCommand("", "kubectl", args...)
		return localPort, nil
	}

	if ReusableRecordedPortForward(ctx, "mcp", McpPortForwardLogPath(statePath), state, expectedState, localPort, CanReachLocalMCPEndpoint) {
		return localPort, nil
	}
	args := kubectlMCPPortForwardArgs(result, localPort)
	if handled, err := EnsureDesktopListener(ctx, args, localPort, CanReachLocalMCPEndpoint); handled {
		return localPort, err
	}
	SweepDeadPortForwardsMatching(ctx, "mcp", args, localPort)
	if CanConnectLocalPort(localPort) {
		adopted, err := adoptForeignMCPPortForward(ctx, statePath, expectedState, args, localPort)
		if err != nil {
			return 0, err
		}
		if adopted {
			return localPort, nil
		}
	}

	ctx.TraceCommand("", "kubectl", args...)

	return startMCPPortForward(ctx, statePath, expectedState, args, localPort)
}

// adoptForeignMCPPortForward reuses an existing forward for this env, errors on a
// foreign holder, and stops a dead erun forward so the caller starts a new one.
func adoptForeignMCPPortForward(ctx core.Context, statePath string, expected McpPortForwardState, expectedArgs []string, localPort int) (bool, error) {
	pid, argv, ok := FindLocalPortHolder(localPort)
	if !ok {
		return false, fmt.Errorf("local MCP port %d is already in use", localPort)
	}
	if !ArgvMatchesExpectedKubectlPortForward(argv, expectedArgs) {
		return false, fmt.Errorf("local MCP port %d is already in use by %s", localPort, FormatHolderForError(pid, argv))
	}
	if !CanReachLocalMCPEndpoint(localPort) {
		if ReplaceStalePortForwardHolder(ctx, "mcp", pid, localPort) {
			return false, nil
		}
		return false, fmt.Errorf("local MCP port %d is held by a stale kubectl port-forward that could not be stopped: %s", localPort, FormatHolderForError(pid, argv))
	}
	adopted := expected
	adopted.ProcessID = pid
	adopted.LogPath = McpPortForwardLogPath(statePath)
	RotatePortForwardLogIfOversized(ctx, "mcp", adopted.LogPath)
	if err := SaveMCPPortForwardState(statePath, adopted); err != nil {
		return false, fmt.Errorf("adopt MCP port-forward (PID %d): %w", pid, err)
	}
	ctx.Trace(fmt.Sprintf("mcp: adopted existing kubectl port-forward on 127.0.0.1:%d (PID %d)", localPort, pid))
	return true, nil
}

func startMCPPortForward(ctx core.Context, statePath string, expectedState McpPortForwardState, args []string, localPort int) (int, error) {
	logPath := McpPortForwardLogPath(statePath)
	expectedState.LogPath = logPath
	process, err := StartPortForwardWithBindRetry(ctx, "mcp", localPort, func() (*os.Process, error) {
		logStart := PortForwardLogSize(logPath)
		p, err := LaunchPortForwardProcessRetrying(func() (*os.Process, error) {
			if err := ctx.OperationContext().Err(); err != nil {
				return nil, err
			}
			return LaunchKubectl(logPath, args)
		})
		if err != nil {
			return nil, err
		}
		expectedState.ProcessID = p.Pid
		if err := SaveMCPPortForwardState(statePath, expectedState); err != nil {
			return p, err
		}
		if err := waitForMCPPortForward(ctx.OperationContext(), localPort, logPath, logStart); err != nil {
			return p, err
		}
		return p, nil
	})
	if err != nil {
		ReleaseUnreachablePortForward(ctx, "mcp", process, localPort, err)
		return 0, err
	}
	return localPort, nil
}

// logStart is where this attempt's output begins in logPath; the caller takes it before launching.
func waitForMCPPortForward(parent context.Context, localPort int, logPath string, logStart int64) error {
	deadline := time.Now().Add(McpPortForwardStartupTimeout)
	for time.Now().Before(deadline) {
		if err := parent.Err(); err != nil {
			return err
		}
		if CanReachLocalMCPEndpoint(localPort) {
			return nil
		}
		// kubectl exits on a failed listen; only this attempt's log output counts.
		if PortForwardLogReportsListenConflict(logPath, logStart) {
			return ListenConflictError(localPort, logPath)
		}
		select {
		case <-parent.Done():
			return parent.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}

	if detail := McpPortForwardTimeoutDetail(logPath); detail != "" {
		return fmt.Errorf("timed out waiting for MCP port-forward on 127.0.0.1:%d: %s; see %s", localPort, detail, logPath)
	}
	return fmt.Errorf("timed out waiting for MCP port-forward on 127.0.0.1:%d; see %s", localPort, logPath)
}

func kubectlMCPPortForwardArgs(result config.OpenResult, localPort int) []string {
	args := make([]string, 0, 8)
	if strings.TrimSpace(result.EnvConfig.KubernetesContext) != "" {
		args = append(args, "--context", result.EnvConfig.KubernetesContext)
	}
	namespace := runtimetarget.KubernetesNamespaceName(result.Tenant, result.Environment)
	if namespace != "" {
		args = append(args, "--namespace", namespace)
	}
	args = append(args,
		"port-forward",
		"deployment/"+runtimetarget.RuntimeReleaseName(result.Tenant),
		fmt.Sprintf("%d:%d", localPort, localports.MCPPortForResult(result)),
		"--address", "127.0.0.1",
	)
	return args
}
