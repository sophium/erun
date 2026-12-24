package kube

import (
	"context"
	"strings"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/config/runtimetarget"
	"github.com/sophium/erun/erun-common/base/model"
)

func KubectlRemoteExecArgs(req config.ShellLaunchParams, script string) []string {
	args := runtimetarget.KubectlTargetArgs(req)
	args = append(args, "exec")
	args = append(args, "deployment/"+runtimetarget.RuntimeReleaseName(req.Tenant), "--", "/bin/sh", "-lc", script)
	return args
}

func RunRemoteCommand(req config.ShellLaunchParams, script string) (model.RemoteCommandResult, error) {
	stdout, stderr, err := LibraryExecInDeployment(context.Background(), req.KubernetesContext, req.Namespace,
		runtimetarget.RuntimeReleaseName(req.Tenant), "", []string{"/bin/sh", "-lc", script})
	return model.RemoteCommandResult{Stdout: stdout, Stderr: stderr}, err
}

func FormatRemoteCommandStderr(stderr string) string {
	stderr = strings.TrimSpace(stderr)
	if stderr == "" {
		return ""
	}
	return ": " + stderr
}
