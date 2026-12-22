package main

import (
	"context"
	"fmt"
	"io"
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
	"github.com/sophium/erun/erun-ui/internal/commandtrace"
)

type reconnectLines func(string)

func (send reconnectLines) Write(data []byte) (int, error) {
	if send != nil {
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if line != "" {
				send(line)
			}
		}
	}
	return len(data), nil
}

// Reconnect has no deployment, wake, alias, activity or interactive shell
// steps. Use one cancellable deployment read for both presence and scale.
func reconnectDesktop(ctx context.Context, result config.OpenResult, onLine func(string)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if result.Tenant == "" || result.Environment == "" || !result.EnvConfig.HasPod() {
		return fmt.Errorf("reconnect requires a pod-backed environment")
	}
	commandtrace.Command("erun", "open", result.Tenant, result.Environment, "--no-shell", "--no-alias-prompt", "--reconnect")
	trace := core.Context{Parent: ctx, Logger: core.NewLoggerWithWriters(core.VerbosityInfo, io.Discard, io.Discard).WithTraceSink(reconnectLines(onLine)), Command: "erun open"}
	target := stop.RuntimeScaleTargetForResult(result)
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
	if err := ctx.Err(); err != nil {
		return err
	}
	if result.EnvConfig.HasAWSCloudAlias() {
		if _, err := hostcreds.RefreshHostAWSCredentials(trace, config.ConfigStore{}, result, cloud.DefaultCloudDependencies()); err != nil {
			trace.Trace("open: host AWS credential refresh failed: " + err.Error())
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := kube.ReclaimOrphanedPortForwardRecords(trace); err != nil {
		trace.Trace("portforward: orphan reclaim skipped: " + err.Error())
	}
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
