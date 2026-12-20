package podwait

import (
	"io"
	"os"

	"github.com/sophium/erun/erun-common/primitive/deploy/observe"

	configpkg "github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/config/execmode"
	"github.com/sophium/erun/erun-common/base/config/runtimetarget"
	"github.com/sophium/erun/erun-common/infra/cloud/runtimewait"
	"github.com/sophium/erun/erun-common/infra/kube"
	"github.com/sophium/erun/erun-common/primitive/shared/opentarget"
)

func WaitForShellDeployment(req configpkg.ShellLaunchParams) error {
	if execmode.CurrentExecutionMode(kube.KubectlDeploymentWaitExecutionOperation) == execmode.ExecutionModeLibrary {
		if err := kube.LibraryWaitForDeploymentAvailable(req.KubernetesContext, req.Namespace, runtimetarget.RuntimeReleaseName(req.Tenant), runtimewait.DefaultShellLaunchWaitTimeout); err != nil {
			return EnrichShellDeploymentError(req, err, ReadDiagnostics)
		}
		return nil
	}
	if err := opentarget.RunOpenKubectl(runtimewait.KubectlDeploymentWaitArgs(req), io.Discard, os.Stderr); err != nil {
		return EnrichShellDeploymentError(req, err, opentarget.RunOpenKubectl)
	}
	return nil
}

func ReadDiagnostics(args []string, stdout, stderr io.Writer) error {
	data, msg, err := observe.RunObserveKubectl(args)
	if err != nil {
		if stderr != nil {
			_, _ = io.WriteString(stderr, msg)
		}
		return err
	}
	if stdout != nil {
		_, err = stdout.Write(data)
	}
	return err
}
