package kube

import (
	"context"
	"fmt"
	"strings"

	"github.com/sophium/erun/erun-common/base/core"
)

// forwardingLinePattern matches kubectl's "Forwarding from 127.0.0.1:<port>" line.
func kubectlContextArgs(kubeContext, namespace string) []string {
	args := make([]string, 0, 4)
	if strings.TrimSpace(kubeContext) != "" {
		args = append(args, "--context", kubeContext)
	}
	if strings.TrimSpace(namespace) != "" {
		args = append(args, "-n", namespace)
	}
	return args
}

// lookupClusterIP returns a placeholder on --dry-run without touching the cluster.
func lookupClusterIP(ctx core.Context, kubeContext, namespace, service string) (string, error) {
	args := append(kubectlContextArgs(kubeContext, namespace), "get", "svc", service, "-o", "jsonpath={.spec.clusterIP}")
	ctx.TraceCommand("", "kubectl", args...)
	if ctx.DryRun {
		return "<cluster-ip>", nil
	}
	ip, err := LibraryServiceClusterIP(context.Background(), kubeContext, namespace, service)
	if err != nil {
		return "", fmt.Errorf("kubectl get svc %s/%s: %w", namespace, service, err)
	}
	return ip, nil
}

// ClusterRegistryForwards owns registry port-forwards; the starting command must Close it.
type ClusterRegistryForwards struct {
	stops []func()
}

// Start returns the local port client-go chose; on --dry-run it returns remotePort without forwarding.
func (f *ClusterRegistryForwards) Start(ctx core.Context, kubeContext, namespace, service string, remotePort int) (int, error) {
	args := append(kubectlContextArgs(kubeContext, namespace), "port-forward", "svc/"+service, fmt.Sprintf(":%d", remotePort))
	ctx.TraceCommand("", "kubectl", args...)
	if ctx.DryRun {
		return remotePort, nil
	}
	port, stop, err := LibraryStartServicePortForward(context.Background(), kubeContext, namespace, service, remotePort)
	if err != nil {
		return 0, fmt.Errorf("port-forward svc/%s: %w", service, err)
	}
	f.stops = append(f.stops, stop)
	return port, nil
}

// Close terminates every forward this manager started.
func (f *ClusterRegistryForwards) Close() {
	for _, stop := range f.stops {
		stop()
	}
	f.stops = nil
}

// ClusterRegistryDepsFor addresses the registry directly in-cluster, else via ClusterIP and port-forward.
func ClusterRegistryDepsFor(ctx core.Context, forwards core.RegistryForwarder) ClusterRegistryDeps {
	return ClusterRegistryDeps{
		InCluster: RunningInCluster(),
		LookupClusterIP: func(kubeContext, namespace, service string) (string, error) {
			return lookupClusterIP(ctx, kubeContext, namespace, service)
		},
		StartPortForward: func(kubeContext, namespace, service string, remotePort int) (int, error) {
			return forwards.Start(ctx, kubeContext, namespace, service, remotePort)
		},
	}
}
