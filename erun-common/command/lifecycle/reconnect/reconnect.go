package reconnect

import (
	"fmt"
	"strings"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/command/lifecycle/stop"
	"github.com/sophium/erun/erun-common/infra/cloud"
	"github.com/sophium/erun/erun-common/infra/cloud/hostcreds"
	"github.com/sophium/erun/erun-common/infra/kube"
	"github.com/sophium/erun/erun-common/primitive/deploy/kubecheck"
	"github.com/sophium/erun/erun-common/primitive/open/portfwd"
	"github.com/sophium/erun/erun-common/primitive/open/sshdlink"
)

// Run reattaches to a running deployment, without a wake, deploy, alias or interactive shell.
func Run(trace core.Context, result config.OpenResult) error {
	ctx := trace.OperationContext()
	if err := ctx.Err(); err != nil {
		return err
	}
	if result.Tenant == "" || result.Environment == "" || !result.EnvConfig.HasPod() {
		return fmt.Errorf("reconnect requires a pod-backed environment")
	}
	target := stop.RuntimeScaleTargetForResult(result)
	if err := requireRunning(trace, result, target); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return PrepareChannels(trace, result)
}

// PrepareChannels refreshes credentials and forwards for an already running pod.
func PrepareChannels(trace core.Context, result config.OpenResult) error {
	ctx := trace.OperationContext()
	target := stop.RuntimeScaleTargetForResult(result)
	refreshCredentials(trace, result)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := kube.ReclaimOrphanedPortForwardRecords(trace); err != nil {
		trace.Trace("portforward: orphan reclaim skipped: " + err.Error())
	}
	return activateChannels(trace, result, target)
}

func activateChannels(trace core.Context, result config.OpenResult, target stop.RuntimeScaleTarget) error {
	ctx := trace.OperationContext()
	var failures []string
	activate := func(kind string, run func(core.Context, config.OpenResult) error) {
		if ctx.Err() != nil {
			return
		}
		if err := run(trace, result); err != nil {
			failures = append(failures, kind+": "+err.Error())
			trace.Trace("open: " + kind + " port-forward unavailable: " + err.Error())
		}
	}
	if result.EnvConfig.SSHD.Enabled {
		activate("SSH", func(c core.Context, r config.OpenResult) error {
			_, err := sshdlink.Activate(c, r, func(req config.ShellLaunchParams, script string) (model.RemoteCommandResult, error) {
				stdout, stderr, err := kube.LibraryExecInDeployment(ctx, req.KubernetesContext, req.Namespace, target.ReleaseName, "", []string{"/bin/sh", "-lc", script})
				return model.RemoteCommandResult{Stdout: stdout, Stderr: stderr}, err
			})
			return err
		})
	}
	activate("MCP", portfwd.NewMCPForwarder())
	activate("API", portfwd.NewAPIForwarder())
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(failures) > 0 {
		return fmt.Errorf("open: port-forward setup failed, so there is no local channel to wait on: %s", strings.Join(failures, "; "))
	}
	return nil
}

func requireRunning(trace core.Context, result config.OpenResult, target stop.RuntimeScaleTarget) error {
	ctx := trace.OperationContext()
	state, err := stop.ReadRuntimeRunStateContext(ctx, trace, target)
	if err != nil {
		return err
	}
	if !state.Present {
		return fmt.Errorf("runtime for %s/%s "+kubecheck.KubernetesDeploymentAbsentMessageMarker+" %q not found in namespace %q); run `erun deploy %s %s` first", target.Tenant, target.Environment, target.ReleaseName, target.Namespace, target.Tenant, target.Environment)
	}
	if stop.DecideRuntimeWake(state, result.EnvConfig.Stopped, true).RefuseStopped {
		return fmt.Errorf("%s/%s is stopped, and a session reconnect does not start it; run `erun open %s %s` to start it again", target.Tenant, target.Environment, target.Tenant, target.Environment)
	}
	return nil
}

func refreshCredentials(trace core.Context, result config.OpenResult) {
	if result.EnvConfig.HasAWSCloudAlias() {
		if _, err := hostcreds.RefreshHostAWSCredentials(trace, config.ConfigStore{}, result, cloud.DefaultCloudDependencies()); err != nil {
			trace.Trace("open: host AWS credential refresh failed: " + err.Error())
		}
	}
}
