package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/config/localports"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/base/seam/bootstrap"
	"github.com/sophium/erun/erun-common/command/doctor"
	"github.com/sophium/erun/erun-common/command/lifecycle/upgrade"
	"github.com/sophium/erun/erun-common/command/setup"
	"github.com/sophium/erun/erun-common/infra/cloud/cloudflare"
	"github.com/sophium/erun/erun-common/infra/cloud/providerlifecycle"
	"github.com/sophium/erun/erun-common/infra/cloud/shelllaunch"
	"github.com/sophium/erun/erun-common/infra/kube"
	"github.com/sophium/erun/erun-common/infra/registry"
	"github.com/sophium/erun/erun-common/primitive/deploy/diagnosis"
	"github.com/sophium/erun/erun-common/primitive/deploy/helmrun"
	"github.com/sophium/erun/erun-common/primitive/deploy/kubecheck"
	"github.com/sophium/erun/erun-common/primitive/deploy/run"
	"github.com/sophium/erun/erun-common/primitive/deploy/spec"
	"github.com/sophium/erun/erun-common/primitive/open/resolve"
	"github.com/sophium/erun/erun-common/primitive/open/sshdlink"
	"github.com/sophium/erun/erun-common/primitive/shared/dockerspec"
	"github.com/sophium/erun/erun-ui/internal/commandtrace"
	"github.com/sophium/erun/erun-ui/internal/terminal"
	"github.com/sophium/erun/erun-ui/internal/uimodel"
)

type desktopPrompt struct {
	in  *bufio.Reader
	out io.Writer
}

func (p desktopPrompt) ask(label string) (string, error) { return p.read(label, false) }
func (p desktopPrompt) read(label string, secret bool) (string, error) {
	_, _ = fmt.Fprintf(p.out, "%s ", label)
	var line []rune
	for {
		r, _, err := p.in.ReadRune()
		if err != nil {
			return "", err
		}
		switch r {
		case 3, 4:
			return "", context.Canceled
		case '\r', '\n':
			_, _ = fmt.Fprint(p.out, "\r\n")
			return strings.TrimSpace(string(line)), nil
		case 8, 127:
			if len(line) > 0 {
				line = line[:len(line)-1]
				if !secret {
					_, _ = fmt.Fprint(p.out, "\b \b")
				}
			}
		default:
			line = append(line, r)
			if !secret {
				_, _ = fmt.Fprint(p.out, string(r))
			}
		}
	}
}

func (a *App) startLibraryCommand(p terminal.StartParams) terminal.PTY {
	commandtrace.Command("erun", p.Args...)
	return terminal.StartStream(a.context(), p, func(parent context.Context, in io.Reader, out io.Writer) error {
		ctx := core.Context{Parent: parent, Stdin: in, Stdout: out, Stderr: out, Command: "erun " + p.Args[0], Logger: core.NewLoggerWithWriters(core.VerbosityInfo, out, out)}
		prompt := desktopPrompt{bufio.NewReader(in), out}
		if p.CommandSelection == nil {
			err := a.cloudSetup(ctx, prompt, p.Args[2])
			if err != nil {
				_, _ = fmt.Fprintf(out, "\r\n%v\r\n", err)
			}
			return err
		}
		sel := *p.CommandSelection
		ctx, finish := core.ActivateEnvTrace(ctx, sel.Tenant, sel.Environment)
		defer finish()
		err := a.environmentCommand(ctx, prompt, sel, p.Args)
		if err != nil {
			_, _ = fmt.Fprintf(out, "\r\n%v\r\n", err)
		}
		return err
	})
}

func (a *App) environmentCommand(ctx core.Context, p desktopPrompt, s uimodel.Selection, args []string) error {
	switch args[0] {
	case "init":
		return a.initializeDesktopEnv(ctx, p, s, args)
	case "upgrade":
		return a.upgradeDesktopEnv(ctx, s)
	case "deploy":
		return fmt.Errorf("cannot resolve a deployable environment for %s/%s", s.Tenant, s.Environment)
	}
	result, err := resolve.ResolveOpen(a.deps.store, model.OpenParams{Tenant: s.Tenant, Environment: s.Environment})
	if err != nil {
		return err
	}
	if args[0] == "sshd" {
		ctx.Info(fmt.Sprintf("==> SSHD init %s/%s", s.Tenant, s.Environment))
		if err = a.initializeDesktopSSH(ctx, result); err != nil {
			ctx.Info(fmt.Sprintf("==> SSHD init failed %s/%s: %v", s.Tenant, s.Environment, err))
			return err
		}
		ctx.Info(fmt.Sprintf("==> SSHD init done %s/%s", s.Tenant, s.Environment))
		return nil
	}
	if args[0] != "doctor" {
		return fmt.Errorf("unknown desktop command %q", args[0])
	}
	req := shelllaunch.ShellLaunchParamsFromResult(result)
	diagnosisResult := diagnosis.RunDeployDiagnosis(ctx, req)
	_, _ = fmt.Fprintf(ctx.Stdout, "Target: %s/%s\r\n%s\r\n%s\r\n%s\r\n", s.Tenant, s.Environment, diagnosisResult.HelmStatus, diagnosisResult.HelmReadError, diagnosisResult.Pods)
	if diagnosisResult.ClusterUnreachable {
		return fmt.Errorf("cluster unreachable")
	}
	inspection, err := doctor.RunDoctorInspection(ctx, nil, req)
	_, _ = fmt.Fprintln(ctx.Stdout, inspection.Stdout, inspection.Stderr)
	return err
}

func (a *App) initializeDesktopEnv(ctx core.Context, p desktopPrompt, s uimodel.Selection, args []string) error {
	confirm := true
	params := bootstrap.BootstrapInitParams{Tenant: s.Tenant, Environment: s.Environment, Type: config.EnvironmentType(s.Type), RuntimeVersion: s.Version, RuntimeVersionDefault: currentBuildInfo().Version, RuntimeImage: s.RuntimeImage, RuntimeRegistry: s.RuntimeRegistry, ImagePullSecrets: s.ImagePullSecrets, KubernetesContext: s.KubernetesContext, ContainerRegistry: s.ContainerRegistry, ErunRegistry: s.ErunRegistry, NoGit: s.NoGit, ConfirmTenant: &s.SetDefaultTenant, ConfirmEnvironment: &confirm}
	if params.Type == "" {
		params.Type = config.EnvironmentTypeRemoteAgent
	}
	if params.Type == config.EnvironmentTypeLocalAgent || params.Type == config.EnvironmentTypeHost {
		params.ProjectRoot = s.LocalRepoPath
	}
	params.RuntimePod.CPU, params.RuntimePod.Memory = s.RuntimeCPU, s.RuntimeMemory
	if s.ClusterRegistry {
		params.ClusterRegistry = &config.ClusterRegistry{Insecure: true}
	}
	if s.ClusterRegistry || s.ErunRegistry {
		params.ContainerRegistry = ""
	}
	for i, arg := range args {
		if arg == "--mcp-auth-public-key" && i+1 < len(args) {
			params.MCPAuthPublicKeyPath = args[i+1]
		}
	}
	deps := setup.BootstrapInitDependencies{Context: ctx, Store: a.deps.store, FindProjectRoot: a.deps.findProjectRoot, EnsureKubernetesNamespace: kube.EnsureKubernetesNamespace, DeployHelmChart: helmrun.LibraryDeployer(ctx.OperationContext()), PromptKubernetesContext: p.ask, PromptContainerRegistry: p.ask, PromptRemoteRepositoryURL: p.ask, PromptCodeCommitSSHKeyID: p.ask, Confirm: p.confirm}
	_, err := setup.RunBootstrapInitWithDependencies(deps, params)
	return err
}

func (p desktopPrompt) confirm(label string) (bool, error) {
	reply, err := p.ask(label + " [y/N]")
	return strings.EqualFold(reply, "yes") || strings.EqualFold(reply, "y"), err
}

func (a *App) upgradeDesktopEnv(ctx core.Context, s uimodel.Selection) error {
	target := model.UpgradeTarget{Tenant: s.Tenant, Environment: s.Environment, VersionOverride: s.Version}
	plan, err := upgrade.ResolveUpgradePlanForStore(ctx, a.deps.store, target, upgrade.UpgradeVersionsResolverForStore(a.deps.store, registry.ResolveRuntimeImageRegistryVersions))
	if err != nil {
		return err
	}
	result := upgrade.RunUpgradePlan(ctx, plan, func(c core.Context, item model.UpgradePlanItem) error {
		return a.runNativeDeploy(c.OperationContext(), model.DeployTarget{Tenant: item.Tenant, Environment: item.Environment, VersionOverride: item.Target}, false, func(line string) { _, _ = fmt.Fprintln(ctx.Stdout, line) })
	})
	if len(result.Failed) > 0 {
		return fmt.Errorf("upgrade failed: %v", result.Failed)
	}
	_, _ = fmt.Fprintf(ctx.Stdout, "Upgrade complete for %s/%s\r\n", s.Tenant, s.Environment)
	return nil
}

func (a *App) initializeDesktopSSH(ctx core.Context, r config.OpenResult) error {
	path, _, err := sshdlink.ResolveSSHDPublicKey(r.EnvConfig.SSHD.PublicKeyPath)
	if err != nil {
		return err
	}
	ssh := &r.EnvConfig.SSHD
	ssh.Enabled = true
	if ssh.WorkspaceSync.Enabled {
		ssh.WorkspaceSync.LocalPath = a.syncRoot(ssh.WorkspaceSync.LocalPath)
	}
	ssh.PublicKeyPath = path
	if ssh.LocalPort == 0 {
		ssh.LocalPort = localports.SSHLocalPortForResult(r)
	}
	if err = a.deps.store.SaveEnvConfig(r.Tenant, r.EnvConfig); err != nil {
		return err
	}
	plan, err := spec.ResolveOpenRuntimeDeploySpec(ctx, a.deps.store, a.deps.findProjectRoot, dockerspec.ResolveDockerBuildContext, kubecheck.ResolveKubernetesDeployContext, time.Now, r, false)
	if err != nil {
		return err
	}
	if err = run.RunDeploySpec(ctx, plan, helmrun.LibraryDeployer(ctx.OperationContext())); err != nil {
		return err
	}
	if _, err = sshdlink.SyncRemoteSSHDKey(ctx, r, kube.RunRemoteCommand); err != nil {
		return err
	}
	_, err = sshdlink.WriteLocalSSHConfig(r)
	return err
}

func (a *App) cloudSetup(ctx core.Context, p desktopPrompt, provider string) error {
	if provider == "aws" {
		profile, err := p.ask("AWS SSO profile (leave empty to configure a new profile)")
		if err != nil {
			return err
		}
		params := model.InitAWSCloudProviderParams{Profile: profile}
		if profile == "" {
			for _, field := range []struct {
				label string
				value *string
			}{{"SSO start URL", &params.SSOStartURL}, {"SSO region", &params.SSORegion}, {"Account ID", &params.AccountID}, {"Role name", &params.RoleName}, {"Region", &params.Region}} {
				if *field.value, err = p.ask(field.label); err != nil {
					return err
				}
			}
		}
		_, err = providerlifecycle.InitAWSCloudProvider(ctx, a.deps.store, params, a.deps.cloudDeps)
		return err
	}
	if provider != "cloudflare" {
		return fmt.Errorf("unsupported cloud provider %q", provider)
	}
	var params model.InitCloudflareCloudProviderParams
	var err error
	if params.AccountID, err = p.ask("Cloudflare account ID"); err != nil {
		return err
	}
	if params.TokenName, err = p.ask("Token name"); err != nil {
		return err
	}
	if params.APIToken, err = p.read("API token (hidden)", true); err != nil {
		return err
	}
	_, err = cloudflare.InitCloudflareCloudProvider(ctx, a.deps.store, params, a.deps.cloudDeps)
	return err
}

func (a *App) syncRoot(fallback string) string {
	if a.deps.findProjectRoot != nil {
		if _, root, err := a.deps.findProjectRoot(); err == nil && strings.TrimSpace(root) != "" {
			return strings.TrimSpace(root)
		}
	}
	return fallback
}
