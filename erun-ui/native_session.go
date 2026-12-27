package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/command/lifecycle/reconnect"
	"github.com/sophium/erun/erun-common/command/lifecycle/stop"
	"github.com/sophium/erun/erun-common/infra/cloud/shelllaunch"
	"github.com/sophium/erun/erun-common/primitive/open/appsession"
	"github.com/sophium/erun/erun-common/primitive/open/podwait"
	"github.com/sophium/erun/erun-common/primitive/open/resolve"
	"github.com/sophium/erun/erun-common/primitive/open/shell"
	"github.com/sophium/erun/erun-ui/internal/commandtrace"
	"github.com/sophium/erun/erun-ui/internal/terminal"
)

func (a *App) startDesktopSession(p terminal.StartParams) (terminal.PTY, error) {
	args := p.Args
	if p.CommandSelection != nil {
		return a.startLibraryCommand(p), nil
	}
	if !a.isDesktopCommand(p) {
		return a.deps.startTerminal(p)
	}
	if len(args) == 3 && slices.Equal(args[:2], []string{"cloud", "init"}) {
		return a.startLibraryCommand(p), nil
	}
	if len(args) < 5 || args[0] != "open" || args[3] != "--app-session" {
		return a.deps.startTerminal(p)
	}
	return a.startPodSession(p)
}

func (a *App) startPodSession(p terminal.StartParams) (terminal.PTY, error) {
	args := p.Args
	target := model.OpenParams{Tenant: args[1], Environment: args[2]}
	result, err := resolve.ResolveOpen(a.deps.store, target)
	if err != nil {
		return nil, err
	}
	commandtrace.Command("erun", args...)
	return terminal.StartStream(a.context(), p, func(ctx context.Context, in io.Reader, out io.Writer) error {
		err := a.runPodTerminal(ctx, result, args, in, out)
		if err != nil && ctx.Err() == nil {
			_, _ = fmt.Fprintf(out, "\r\n%v\r\n", err)
		}
		return err
	}), nil
}

func (a *App) runPodTerminal(ctx context.Context, result config.OpenResult, args []string, in io.Reader, out io.Writer) error {
	trace := core.Context{Parent: ctx, Command: "erun open", Logger: core.NewLoggerWithWriters(core.VerbosityInfo, out, out)}
	trace, finish := core.ActivateEnvTrace(trace, result.Tenant, result.Environment)
	defer finish()
	result, err := shell.EnsureLocalPortRangePersisted(trace, a.deps.store.SaveEnvConfig, result)
	if err != nil {
		return err
	}
	wake, err := stop.EnsureEnvironmentAwake(trace, stop.WakeEnvironmentParams{Result: result, SaveEnvConfig: a.deps.store.SaveEnvConfig, Reconnect: slices.Contains(args, "--reconnect")})
	if err != nil {
		return err
	}
	result.EnvConfig = wake.EnvConfig
	req := shelllaunch.ShellLaunchParamsFromResult(result)
	req.AppSession = args[4]
	req.AI = slices.Contains(args, "--ai")
	req.Contribute = slices.Contains(args, "--contribute")
	shell.TraceShellPreview(trace, req)
	return a.attachPod(trace, result, req, in, out)
}

func (a *App) attachPod(trace core.Context, result config.OpenResult, req config.ShellLaunchParams, in io.Reader, out io.Writer) error {
	ctx := trace.OperationContext()
	for ctx.Err() == nil {
		if err := podwait.WaitForShellDeploymentContext(ctx, req); err != nil {
			return err
		}
		if err := reconnect.PrepareChannels(trace, result); err != nil {
			// A failed optional forward must not take down a working shell.
			trace.Trace(err.Error())
		}
		err := shell.ExecStreams(ctx, req, in, out, out)
		switch {
		case errors.Is(err, shell.ErrShellPodReplaced):
			continue
		case errors.Is(err, shell.ErrShellSessionTakenOver):
			_, _ = fmt.Fprintln(out, appsession.ShellSessionTakenOverNotice)
			return nil
		case errors.Is(err, shell.ErrShellReattachDeploy):
			target := model.DeployTarget{Tenant: result.Tenant, Environment: result.Environment, RepoPath: result.RepoPath}
			if err = a.runNativeDeploy(ctx, target, result.EnvConfig.ResolvedType() == config.EnvironmentTypeLocalAgent, func(line string) { _, _ = fmt.Fprintln(out, line) }); err != nil {
				return err
			}
		default:
			return err
		}
	}
	return ctx.Err()
}

func (a *App) isDesktopCommand(p terminal.StartParams) bool {
	return core.DesktopPolicyEnabled() && os.Getenv("ERUN_APP_CLI") == "" && p.Executable == a.deps.resolveCLIPath()
}
