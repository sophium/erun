package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/sophium/erun/erun-common/base/core"

	"github.com/sophium/erun/erun-common/base/config/runtimetarget"
	"github.com/sophium/erun/erun-common/infra/kube"
	"github.com/sophium/erun/erun-ui/internal/commandtrace"
	"github.com/sophium/erun/erun-ui/internal/uimodel"
)

// execInRuntimePod uses kubectl exec rather than the MCP edge so it works while the edge is down.
func (a *App) execInRuntimePod(ctx context.Context, selection uimodel.Selection, script string) (string, error) {
	if a.deps.execRuntimePod != nil {
		return a.deps.execRuntimePod(ctx, selection, script)
	}
	return "", fmt.Errorf("runtime pod exec is unavailable")
}

func execInRuntimePodViaKubectl(ctx context.Context, selection uimodel.Selection, store erunUIStore, script string) (string, error) {
	if store == nil {
		return "", fmt.Errorf("configuration store is unavailable")
	}
	envConfig, _, err := store.LoadEnvConfig(selection.Tenant, selection.Environment)
	if err != nil {
		return "", err
	}
	kubernetesContext := strings.TrimSpace(envConfig.KubernetesContext)
	if kubernetesContext == "" {
		return "", fmt.Errorf("environment has no kubernetes context")
	}
	namespace := runtimetarget.KubernetesNamespaceName(selection.Tenant, selection.Environment)
	deployment := runtimetarget.RuntimeReleaseName(selection.Tenant)
	args := []string{
		"--context", kubernetesContext, "--namespace", namespace,
		"exec", "deployment/" + deployment, "--", "/bin/sh", "-c", script,
	}
	commandtrace.Command("kubectl", args...)
	if core.HasBinaryOverride("kubectl") {
		raw, e := core.CommandContext(ctx, "kubectl", args...).Output()
		if e != nil {
			return "", fmt.Errorf("%w: %s", e, core.StderrFromExitError(e))
		}
		return strings.TrimRight(string(raw), "\n"), nil
	}
	stdout, stderr, err := kube.LibraryExecInDeployment(ctx, kubernetesContext, namespace, deployment, "", []string{"/bin/sh", "-c", script})
	if err != nil {
		if strings.TrimSpace(stderr) != "" {
			return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr))
		}
		return "", err
	}
	return strings.TrimRight(stdout, "\n"), nil
}
