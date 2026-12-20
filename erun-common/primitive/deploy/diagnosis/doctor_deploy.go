package diagnosis

import (
	"context"

	"github.com/sophium/erun/erun-common/infra/kube"

	"strings"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/config/runtimetarget"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/primitive/deploy/observe"
)

func helmStatusArgs(req config.ShellLaunchParams) []string {
	args := []string{"status", runtimetarget.RuntimeReleaseName(req.Tenant)}
	if strings.TrimSpace(req.Namespace) != "" {
		args = append(args, "--namespace", req.Namespace)
	}
	if strings.TrimSpace(req.KubernetesContext) != "" {
		args = append(args, "--kube-context", req.KubernetesContext)
	}
	return args
}

func deployDiagnosisPodArgs(req config.ShellLaunchParams) []string {
	args := runtimetarget.KubectlTargetArgs(req)
	return append(args, "get", "pods", "-o", "wide")
}

// RunDeployDiagnosis probes why a deploy may have failed. It is read-only, so it
// also runs under --dry-run.
func RunDeployDiagnosis(ctx core.Context, req config.ShellLaunchParams) model.DeployDiagnosisResult {
	helmArgs := helmStatusArgs(req)
	ctx.TraceCommand("", "helm", helmArgs...)
	podArgs := deployDiagnosisPodArgs(req)
	ctx.TraceCommand("", "kubectl", podArgs...)
	helmStatus, helmErr := runDoctorDiagnosisCommand("helm", helmArgs)
	// Resolve applicability first so every return distinguishes "not applicable" from "could not run".
	result := model.DeployDiagnosisResult{
		HelmStatus:       helmStatus,
		AgentCredentials: runtimeAgentCredentialApplicability(req),
	}
	if helmErr != nil && !observe.IsHelmReleaseNotFound(helmStatus) {
		result.HelmReadError = observe.ObserveHelmReadErrorMessage(runtimetarget.RuntimeReleaseName(req.Tenant), req.Namespace, helmStatus, helmErr)
		result.ClusterUnreachable = observe.KubernetesAPIServerUnreachableSignal(helmStatus)
	}
	if result.ClusterUnreachable {
		return result
	}
	pods, podsErr := runDoctorDiagnosisCommand("kubectl", podArgs)
	result.Pods = pods
	if podsErr != nil {
		result.ClusterUnreachable = observe.KubernetesAPIServerUnreachableSignal(pods)
	}
	if result.ClusterUnreachable {
		return result
	}
	result.AgentCredentials = inspectRuntimeAgentCredentials(ctx, req)
	return result
}

// runDoctorDiagnosisCommand folds stderr into the output, which is itself
// diagnostic, and still returns the command's error.
func runDoctorDiagnosisCommand(name string, args []string) (string, error) {
	if core.HasBinaryOverride(name) {
		out, err := core.Command(name, args...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	var out []byte
	var err error
	if name == "helm" {
		out, err = kube.ReadHelm(context.Background(), args)
	} else {
		out, _, err = observe.RunObserveKubectl(args)
	}
	if err != nil {
		return err.Error(), err
	}
	return strings.TrimSpace(string(out)), nil
}

// RecommendedDeployRecovery picks one recovery: clearing pending and rolling back
// are alternatives, and running both would step back a further revision. It never
// recommends rollback when HelmReadError says the read is untrusted.
func RecommendedDeployRecovery(diagnosis model.DeployDiagnosisResult) (model.DeployRecoveryAction, bool) {
	if strings.TrimSpace(diagnosis.HelmReadError) != "" {
		return "", false
	}
	status := strings.ToLower(strings.TrimSpace(diagnosis.HelmStatus))
	switch {
	case status == "":
		return "", false
	case strings.Contains(status, "not found"):
		return "", false
	case strings.Contains(status, "pending-install"),
		strings.Contains(status, "pending-upgrade"),
		strings.Contains(status, "pending-rollback"):
		return model.DeployRecoveryClearPendingHelm, true
	case strings.Contains(status, "status: deployed"):
		return "", false
	default:
		return model.DeployRecoveryRollback, true
	}
}
