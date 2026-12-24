package kube

import (
	"context"
	"io"

	"github.com/sophium/erun/erun-common/base/core"
)

func execDeploymentOverride(ctx context.Context, contextName, namespace, deployment, container string, command []string, stdin io.Reader, stdout, stderr io.Writer, tty bool) error {
	args := kubernetesContextArgs(contextName)
	if namespace != "" {
		args = append(args, "--namespace", namespace)
	}
	args = append(args, "exec")
	switch {
	case tty && stdin != nil:
		args = append(args, "-it")
	case tty:
		args = append(args, "-t")
	case stdin != nil:
		args = append(args, "-i")
	}
	args = append(args, "deployment/"+deployment)
	if container != "" {
		args = append(args, "-c", container)
	}
	cmd := core.CommandContext(ctx, "kubectl", append(append(args, "--"), command...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	return cmd.Run()
}

// LibraryExecInDeploymentStreams runs a process through the Kubernetes exec API.
func LibraryExecInDeploymentStreams(ctx context.Context, contextName, namespace, deployment, container string, command []string, stdin io.Reader, stdout, stderr io.Writer, tty bool) error {
	if core.HasBinaryOverride("kubectl") {
		return execDeploymentOverride(ctx, contextName, namespace, deployment, container, command, stdin, stdout, stderr, tty)
	}
	return execDeploymentLibrary(ctx, contextName, namespace, deployment, container, command, stdin, stdout, stderr, tty)
}
