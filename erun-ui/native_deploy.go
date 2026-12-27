package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/sophium/erun/erun-common/base/config/projectroot"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/base/seam/cloudstore"
	"github.com/sophium/erun/erun-common/infra/cloud/contextpower"
	"github.com/sophium/erun/erun-common/infra/kube"
	"github.com/sophium/erun/erun-common/orchestration/build"
	"github.com/sophium/erun/erun-common/orchestration/execute"
	"github.com/sophium/erun/erun-common/primitive/build/dockerimage"
	"github.com/sophium/erun/erun-common/primitive/build/script"
	"github.com/sophium/erun/erun-common/primitive/deploy/helmrun"
	"github.com/sophium/erun/erun-common/primitive/deploy/kubecheck"
	"github.com/sophium/erun/erun-common/primitive/deploy/run"
	"github.com/sophium/erun/erun-common/primitive/deploy/runtimeversion"
	"github.com/sophium/erun/erun-common/primitive/deploy/spec"
	"github.com/sophium/erun/erun-common/primitive/push"
	"github.com/sophium/erun/erun-common/primitive/shared/dockerspec"
	"github.com/sophium/erun/erun-ui/internal/commandtrace"
)

func (a *App) runNativeDeploy(parent context.Context, target model.DeployTarget, local bool, onLine func(string)) (err error) {
	if err := parent.Err(); err != nil {
		return err
	}
	store := a.deps.store
	ctx := core.Context{Parent: parent, Command: "erun deploy", Logger: core.NewLoggerWithWriters(core.VerbosityInfo, reconnectLines(onLine), reconnectLines(onLine))}
	if cloud, ok := any(store).(cloudstore.CloudContextStore); ok {
		ctx.KubernetesContextPreflight = contextpower.CloudContextPreflight(cloud, a.deps.cloudContextDeps)
	}
	find := a.deps.findProjectRoot
	dir := target.RepoPath
	if dir != "" {
		find = func() (string, string, error) { return projectroot.FindProjectRootFromDir(dir) }
	}
	target.RepoPath = ""
	if local {
		if err = a.buildAndPushNative(ctx, find, dir, &target); err != nil {
			return err
		}
	}
	if err = parent.Err(); err != nil {
		return err
	}
	ctx.Command = "erun deploy"
	traceNativeDeploy(dir, target)
	ctx, finish := core.ActivateEnvTrace(ctx, target.Tenant, target.Environment)
	defer finish()
	specs, err := spec.ResolveCurrentDeploySpecs(ctx, store, find, dockerspec.ResolveDockerBuildContext, kubecheck.ResolveKubernetesDeployContext, time.Now, target)
	if err != nil {
		return err
	}
	deploy := helmrun.WrapHelmChartDeployerWithNamespaceEnsure(kube.EnsureKubernetesNamespace, helmrun.LibraryDeployer(parent))
	if err = run.RunDeploySpecs(ctx, specs, deploy); err != nil {
		return err
	}
	return runtimeversion.PersistRuntimeVersionFromDeploySpecs(ctx, specs, store.SaveEnvConfig, runtimeversion.ResolveDeployedHelmReleaseVersion)
}

func traceNativeDeploy(dir string, target model.DeployTarget) {
	args := []string{"deploy", target.Tenant, target.Environment}
	if target.VersionOverride != "" {
		args = append(args, "--version", target.VersionOverride)
	} else {
		args = append(args, "--current")
	}
	if target.RuntimeImageOverride != "" {
		args = append(args, "--runtime-image", target.RuntimeImageOverride)
	}
	if target.Force {
		args = append(args, "--force")
	}
	if len(target.Components) > 0 {
		args = append(args, "--components", strings.Join(target.Components, ","))
	}
	if target.MCPAuthPublicKeyPath != "" {
		args = append(args, "--mcp-auth-public-key", target.MCPAuthPublicKeyPath)
	}
	commandtrace.InDirectory(dir, "erun", args...)
}

func (a *App) buildAndPushNative(ctx core.Context, find func() (string, string, error), dir string, target *model.DeployTarget) error {
	store := a.deps.store
	ctx.Command = "erun build"
	docker := model.DockerCommandTarget{NoIncremental: target.Force}
	args := []string{"build", "--output", "json"}
	if target.Force {
		args = append(args, "--no-incremental")
	}
	commandtrace.InDirectory(dir, "erun", args...)
	plan, err := build.ResolveBuildExecution(ctx, store, find, dockerspec.ResolveDockerBuildContext, time.Now, docker)
	if err != nil {
		return err
	}
	publish := func(c core.Context, input model.DockerPushSpec) error { return push.RunDockerPush(c, input, nil) }
	if err = execute.RunBuildExecution(ctx, plan, script.BuildScriptRunner, dockerimage.DockerImageBuilder, publish, store, a.deps.cloudDeps); err != nil {
		return err
	}
	target.VersionOverride = strings.TrimSpace(build.NewBuildResult(plan).Version)
	if target.VersionOverride == "" {
		return fmt.Errorf("build did not produce a version")
	}
	if err = ctx.OperationContext().Err(); err != nil {
		return err
	}
	ctx.Command = "erun push"
	commandtrace.InDirectory(dir, "erun", "push", "--version", target.VersionOverride)
	planPush, err := build.ResolveDockerPushExecution(ctx, store, find, dockerspec.ResolveDockerBuildContext, time.Now, model.DockerCommandTarget{VersionOverride: target.VersionOverride})
	if err != nil {
		return err
	}
	if err = build.RunDockerPushExecution(ctx, planPush, dockerimage.DockerImageBuilder, publish); err != nil {
		return err
	}
	return nil
}
