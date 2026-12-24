package doctor

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/sophium/erun/erun-common/infra/helm"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/config/runtimetarget"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/base/seam/helmdeploy"
	"github.com/sophium/erun/erun-common/infra/cloud/runtimewait"
	recoverypkg "github.com/sophium/erun/erun-common/primitive/deploy/recovery"
)

// DeployRecoveryActionPromptLabel is the confirm prompt shown before the action runs.
func DeployRecoveryActionPromptLabel(action model.DeployRecoveryAction, req config.ShellLaunchParams) string {
	target := strings.TrimSpace(req.Tenant) + "/" + strings.TrimSpace(req.Environment)
	switch action {
	case model.DeployRecoveryClearPendingHelm:
		return fmt.Sprintf("Clear the stuck pending helm release for %s?", target)
	case model.DeployRecoveryRollback:
		return fmt.Sprintf("Roll back %s to its last successful revision?", target)
	default:
		return fmt.Sprintf("Run deploy recovery %q for %s?", action, target)
	}
}

// DeployRecoveryActionWithoutPromptHint names the flag that skips the prompt,
// for a caller whose stdin hit EOF.
func DeployRecoveryActionWithoutPromptHint(action model.DeployRecoveryAction) string {
	switch action {
	case model.DeployRecoveryClearPendingHelm:
		return "Re-run with --clear-pending-helm to run it without a prompt."
	case model.DeployRecoveryRollback:
		return "Re-run with --rollback to run it without a prompt."
	default:
		return "Re-run with the matching flag to run it without a prompt."
	}
}

// DeployRecoveryActionDescription is the one-line "Running: …" label.
func DeployRecoveryActionDescription(action model.DeployRecoveryAction) string {
	switch action {
	case model.DeployRecoveryClearPendingHelm:
		return "Clear pending helm release"
	case model.DeployRecoveryRollback:
		return "Roll back to the last successful revision"
	default:
		return string(action)
	}
}

func helmRollbackArgs(req config.ShellLaunchParams) []string {
	// With no revision, helm rolls back to the previous release.
	args := []string{"rollback", runtimetarget.RuntimeReleaseName(req.Tenant)}
	if strings.TrimSpace(req.Namespace) != "" {
		args = append(args, "--namespace", req.Namespace)
	}
	if strings.TrimSpace(req.KubernetesContext) != "" {
		args = append(args, "--kube-context", req.KubernetesContext)
	}
	return append(args, "--wait", "--timeout", runtimewait.DefaultShellLaunchWaitTimeout)
}

// RunDeployRecovery runs the helm recovery; dry-run does not mutate the cluster.
func RunDeployRecovery(ctx core.Context, req config.ShellLaunchParams, action model.DeployRecoveryAction) (string, error) {
	switch action {
	case model.DeployRecoveryClearPendingHelm:
		recovery := helmdeploy.HelmReleaseRecoveryParams{
			ReleaseName:       runtimetarget.RuntimeReleaseName(req.Tenant),
			Namespace:         strings.TrimSpace(req.Namespace),
			KubernetesContext: strings.TrimSpace(req.KubernetesContext),
			Verbosity:         ctx.Verbosity,
		}
		ctx.TraceCommand("", recoverypkg.HelmReleaseRecoveryCommand(recovery).Name, recoverypkg.HelmReleaseRecoveryCommand(recovery).Args...)
		if ctx.DryRun {
			return "", nil
		}
		var out bytes.Buffer
		recovery.Stdout = &out
		recovery.Stderr = &out
		err := recoverypkg.ClearHelmReleasePendingOperation(recovery)
		return strings.TrimSpace(out.String()), err
	case model.DeployRecoveryRollback:
		args := helmRollbackArgs(req)
		ctx.TraceCommand("", "helm", args...)
		if ctx.DryRun {
			return "", nil
		}
		var out bytes.Buffer
		if core.HasBinaryOverride("helm") {
			raw, err := core.Command("helm", args...).CombinedOutput()
			return strings.TrimSpace(string(raw)), err
		}
		err := helm.Rollback(req.KubernetesContext, req.Namespace, runtimetarget.RuntimeReleaseName(req.Tenant), runtimewait.DefaultShellLaunchWaitTimeout, &out)
		return strings.TrimSpace(out.String()), err
	default:
		return "", fmt.Errorf("unsupported deploy recovery action %q", action)
	}
}
