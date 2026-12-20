package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/sophium/erun/erun-common/base/config/runtimetarget"
	"github.com/sophium/erun/erun-common/infra/kube"
	"github.com/sophium/erun/erun-common/primitive/open/runtimeref"
	"github.com/sophium/erun/erun-ui/internal/commandtrace"
	tenantsvc "github.com/sophium/erun/erun-ui/internal/tenant"
)

func loadAPILog(ctx context.Context, input tenantsvc.DashboardInput) (string, error) {
	kubernetesContext := strings.TrimSpace(input.KubernetesContext)
	tenant := strings.TrimSpace(input.Tenant)
	environment := strings.TrimSpace(input.Environment)
	if kubernetesContext != "" && tenant != "" && environment != "" {
		return loadAPILogFromKubernetes(ctx, kubernetesContext, tenant, environment)
	}
	if mcpURL := strings.TrimSpace(input.MCPURL); mcpURL != "" {
		return loadAPILogFromMCP(ctx, mcpURL, input.MCPBearer)
	}
	return "", fmt.Errorf("tenant dashboard needs a Kubernetes context or MCP URL to load API logs")
}

func loadAPILogFromKubernetes(ctx context.Context, kubernetesContext, tenant, environment string) (string, error) {
	namespace := runtimetarget.KubernetesNamespaceName(tenant, environment)
	// A selector names the replica; Recreate rollouts briefly have two matching pods.
	selector := "app=" + runtimeref.APIDeploymentName(tenant)
	commandtrace.Command("kubectl", "--context", kubernetesContext, "--namespace", namespace,
		"logs", "-l", selector, "--prefix", "-c", "erun-backend-api", "--tail", "400")
	return kube.LibraryPodLogsBySelector(ctx, kubernetesContext, namespace, selector, "erun-backend-api", 400)
}
