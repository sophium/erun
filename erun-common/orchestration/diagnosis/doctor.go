package diagnosis

import (
	"context"
	"strings"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/config/runtimetarget"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/base/seam/runtimepod"
	"github.com/sophium/erun/erun-common/infra/cloud/runtimewait"
	"github.com/sophium/erun/erun-common/infra/kube"
	"github.com/sophium/erun/erun-common/primitive/open/resolve"
)

func ResolveDoctorTarget(store config.OpenStore, params model.OpenParams) (config.OpenResult, error) {
	return resolve.ResolveOpen(store, params)
}

func PreviewRuntimeContainerCommand(req config.ShellLaunchParams, container, script string) kube.RemoteCommandPreview {
	return kube.RemoteCommandPreview{
		Args:   kubectlContainerExecArgs(req, container, script),
		Script: script,
	}
}

func RunTracedRuntimeContainerCommand(ctx core.Context, runner runtimepod.RuntimeContainerCommandRunnerFunc, req config.ShellLaunchParams, container, label, script string) (model.RemoteCommandResult, error) {
	preview := PreviewRuntimeContainerCommand(req, container, script)
	traceArgs := append([]string{}, preview.Args...)
	if len(traceArgs) > 0 {
		traceArgs[len(traceArgs)-1] = "<remote-script>"
	}
	ctx.TraceCommand("", "kubectl", traceArgs...)
	ctx.TraceBlock(label, script)
	if ctx.DryRun {
		return model.RemoteCommandResult{}, nil
	}
	if runner == nil {
		runner = RunRuntimeContainerCommand
	}
	result, err := runner(req, container, script)
	if err != nil {
		return result, runtimewait.NormalizeDoctorKubectlError(req, result.Stderr, err)
	}
	return result, nil
}

func RunRuntimeContainerCommand(req config.ShellLaunchParams, container, script string) (model.RemoteCommandResult, error) {
	stdout, stderr, err := kube.LibraryExecInDeployment(context.Background(), req.KubernetesContext, req.Namespace,
		runtimetarget.RuntimeReleaseName(req.Tenant), container, []string{"/bin/sh", "-lc", script})
	return model.RemoteCommandResult{Stdout: stdout, Stderr: stderr}, err
}

func kubectlContainerExecArgs(req config.ShellLaunchParams, container, script string) []string {
	args := runtimetarget.KubectlTargetArgs(req)
	args = append(args, "exec", "-c", strings.TrimSpace(container))
	args = append(args, "deployment/"+runtimetarget.RuntimeReleaseName(req.Tenant), "--", "/bin/sh", "-lc", script)
	return args
}
