package portfwd

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/config/localports"
	"github.com/sophium/erun/erun-common/base/config/runtimetarget"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/infra/kube"
	"github.com/sophium/erun/erun-common/primitive/open/runtimeref"
)

func NewAPIForwarder() APIForwarder {
	return func(ctx core.Context, result config.OpenResult) error {
		_, err := ensureAPIPortForward(ctx, result)
		return err
	}
}

func ensureAPIPortForward(ctx core.Context, result config.OpenResult) (int, error) {
	localPort := localports.APIPortForResult(result)
	statePath, err := apiPortForwardStatePath(result.Tenant, result.Environment, ctx.DryRun)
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

	apiDeployment := runtimeref.APIDeploymentName(result.Tenant)
	ctx.TraceCommand("", "kubectl", kube.KubectlGetDeploymentArgs(expectedState.KubernetesContext, expectedState.Namespace, apiDeployment)...)

	if ctx.DryRun {
		return ensureAPIPortForwardDryRun(ctx, result, state, expectedState, localPort)
	}

	exists, err := kube.DeploymentPresentContext(ctx.OperationContext(), expectedState.KubernetesContext, expectedState.Namespace, apiDeployment)
	if err != nil {
		return 0, err
	}
	if !exists {
		ctx.Trace(fmt.Sprintf("open: %s deployment not present in %s; skipping API port-forward", apiDeployment, expectedState.Namespace))
		ReapRecordedPortForwardProcess(StateMatchesMCPTarget(state, expectedState), state.ProcessID, localPort)
		return 0, nil
	}

	if ReusableRecordedPortForward(ctx, "api", McpPortForwardLogPath(statePath), state, expectedState, localPort, canReachLocalAPIEndpoint) {
		return localPort, nil
	}
	args := kubectlAPIPortForwardArgs(result, localPort)
	if handled, err := EnsureDesktopListener(ctx, args, localPort, canReachLocalAPIEndpoint); handled {
		return localPort, err
	}
	SweepDeadPortForwardsMatching(ctx, "api", args, localPort)
	if CanConnectLocalPort(localPort) {
		adopted, err := adoptForeignAPIPortForward(ctx, statePath, expectedState, args, localPort)
		if err != nil {
			return 0, err
		}
		if adopted {
			return localPort, nil
		}
	}

	ctx.TraceCommand("", "kubectl", args...)

	return startAPIPortForward(ctx, statePath, expectedState, args, localPort)
}

// ensureAPIPortForwardDryRun previews the forward without reading the cluster;
// it is conditional on the deployment presence check the caller traces.
func ensureAPIPortForwardDryRun(ctx core.Context, result config.OpenResult, state, expectedState McpPortForwardState, localPort int) (int, error) {
	args := kubectlAPIPortForwardArgs(result, localPort)
	if previewed, port := PreviewAdoptOrConflict(ctx, "api", localPort, args, canReachLocalAPIEndpoint); previewed {
		return port, nil
	}
	PreviewClearRecordedPortForward(ctx, "api", StateMatchesMCPTarget(state, expectedState), state.ProcessID, localPort)
	PreviewSweepDeadPortForwardsMatching(ctx, "api", args, localPort)
	apiDeployment := runtimeref.APIDeploymentName(result.Tenant)
	ctx.Trace(fmt.Sprintf("open: port-forwarding service/%s if the check above finds the deployment present", apiDeployment))
	return localPort, nil
}

func adoptForeignAPIPortForward(ctx core.Context, statePath string, expected McpPortForwardState, expectedArgs []string, localPort int) (bool, error) {
	pid, argv, ok := FindLocalPortHolder(localPort)
	if !ok {
		return false, fmt.Errorf("local API port %d is already in use", localPort)
	}
	if !ArgvMatchesExpectedKubectlPortForward(argv, expectedArgs) {
		return false, fmt.Errorf("local API port %d is already in use by %s", localPort, FormatHolderForError(pid, argv))
	}
	if !canReachLocalAPIEndpoint(localPort) {
		if ReplaceStalePortForwardHolder(ctx, "api", pid, localPort) {
			return false, nil
		}
		return false, fmt.Errorf("local API port %d is held by a stale kubectl port-forward that could not be stopped: %s", localPort, FormatHolderForError(pid, argv))
	}
	adopted := expected
	adopted.ProcessID = pid
	adopted.LogPath = McpPortForwardLogPath(statePath)
	RotatePortForwardLogIfOversized(ctx, "api", adopted.LogPath)
	if err := SaveMCPPortForwardState(statePath, adopted); err != nil {
		return false, fmt.Errorf("adopt API port-forward (PID %d): %w", pid, err)
	}
	ctx.Trace(fmt.Sprintf("api: adopted existing kubectl port-forward on 127.0.0.1:%d (PID %d)", localPort, pid))
	return true, nil
}

func startAPIPortForward(ctx core.Context, statePath string, expectedState McpPortForwardState, args []string, localPort int) (int, error) {
	logPath := McpPortForwardLogPath(statePath)
	expectedState.LogPath = logPath
	process, err := StartPortForwardWithBindRetry(ctx, "api", localPort, func() (*os.Process, error) {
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
		if err := waitForAPIPortForward(ctx.OperationContext(), localPort, logPath, logStart); err != nil {
			return p, err
		}
		return p, nil
	})
	if err != nil {
		ReleaseUnreachablePortForward(ctx, "api", process, localPort, err)
		return 0, err
	}
	return localPort, nil
}

// logStart is where this attempt's output begins in logPath; the caller takes it before launching.
func waitForAPIPortForward(parent context.Context, localPort int, logPath string, logStart int64) error {
	deadline := time.Now().Add(McpPortForwardStartupTimeout)
	for time.Now().Before(deadline) {
		if err := parent.Err(); err != nil {
			return err
		}
		if canReachLocalAPIEndpoint(localPort) {
			return nil
		}
		// kubectl exits on a failed listen, so report the conflict promptly for the bind retry.
		if PortForwardLogReportsListenConflict(logPath, logStart) {
			return ListenConflictError(localPort, logPath)
		}
		select {
		case <-parent.Done():
			return parent.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	if detail := apiPortForwardTimeoutDetail(logPath); detail != "" {
		return fmt.Errorf("timed out waiting for API port-forward on 127.0.0.1:%d: %s; see %s", localPort, detail, logPath)
	}
	return fmt.Errorf("timed out waiting for API port-forward on 127.0.0.1:%d; see %s", localPort, logPath)
}

func kubectlAPIPortForwardArgs(result config.OpenResult, localPort int) []string {
	args := make([]string, 0, 8)
	if strings.TrimSpace(result.EnvConfig.KubernetesContext) != "" {
		args = append(args, "--context", result.EnvConfig.KubernetesContext)
	}
	namespace := runtimetarget.KubernetesNamespaceName(result.Tenant, result.Environment)
	if namespace != "" {
		args = append(args, "--namespace", namespace)
	}
	// The remote side is the environment's own API service port, which deploy
	// renders from the same per-env allocation (or the chart default 17033).
	servicePort := localports.APIServicePortForResult(result)
	args = append(args,
		"port-forward",
		fmt.Sprintf("service/%s", runtimeref.APIDeploymentName(result.Tenant)),
		fmt.Sprintf("%d:%d", localPort, servicePort),
		"--address", "127.0.0.1",
	)
	return args
}

func apiPortForwardStatePath(tenant, environment string, dryRun bool) (string, error) {
	return PortForwardStatePath("api", tenant, environment, dryRun)
}

func canReachLocalAPIEndpoint(port int) bool {
	if port <= 0 {
		return false
	}
	client := http.Client{Timeout: 500 * time.Millisecond}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/healthz", port))
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

func apiPortForwardTimeoutDetail(logPath string) string {
	detail := McpPortForwardTimeoutDetail(logPath)
	if detail == "" {
		return ""
	}
	return strings.ReplaceAll(detail, "MCP", "API")
}
