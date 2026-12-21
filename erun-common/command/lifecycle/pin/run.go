package pin

import (
	"context"
	"fmt"
	"strings"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/config/repopath"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/base/seam/projectroot"
	"github.com/sophium/erun/erun-common/infra/registry"
)

type Request struct {
	Version string
	Latest  bool
	Revert  bool
}

func orNone(value string) string {
	if strings.TrimSpace(value) == "" {
		return "(none published)"
	}
	return value
}

// Run resolves a plan and applies it unless the caller requested a preview.
func Run(ctx context.Context, cmdCtx core.Context, result config.OpenResult, request Request, saveEnvConfig func(string, config.EnvConfig) error, listEnvConfigs func(string) ([]config.EnvConfig, error), findProjectRoot projectroot.ProjectFinderFunc) (model.PinPlan, error) {
	projectRoot, viaCwdFallback, err := resolvePinProjectRoot(result, listEnvConfigs, findProjectRoot)
	if err != nil {
		return model.PinPlan{}, err
	}
	targetVersion, err := resolvePinTarget(ctx, cmdCtx, result, request, projectRoot)
	if err != nil {
		return model.PinPlan{}, err
	}

	plan, err := ResolvePinPlan(projectRoot, result.Tenant, result.Environment, result.EnvConfig, targetVersion)
	if err != nil {
		return model.PinPlan{}, err
	}
	if viaCwdFallback {
		plan.ProjectRootNote = DescribeCwdFallbackProjectRoot(cmdCtx, plan)
	}
	AnnotatePinPlanBaseFreshness(cmdCtx, &plan)
	tracePinPlan(cmdCtx, plan)

	if plan.Aligned() {
		cmdCtx.Info(fmt.Sprintf("%s/%s is already pinned to %s — nothing to change.", result.Tenant, result.Environment, plan.Target))
		return plan, nil
	}
	if cmdCtx.DryRun {
		return plan, nil
	}
	return plan, applyPinCommand(cmdCtx, projectRoot, result, plan, saveEnvConfig)
}

// applyPinCommand writes a resolved, drifted plan.
func applyPinCommand(cmdCtx core.Context, projectRoot string, result config.OpenResult, plan model.PinPlan, saveEnvConfig func(string, config.EnvConfig) error) error {
	// Recorded first so a revert has a target even if the rewrite fails partway.
	if err := RecordPinPrevious(projectRoot, result.Tenant, result.Environment, plan.Previous); err != nil {
		return err
	}
	if err := ApplyPinPlan(plan); err != nil {
		return err
	}
	if err := savePinnedEnvConfig(result, plan, saveEnvConfig); err != nil {
		return err
	}
	// Rewritten Chart.yaml files and their locks must agree or the next deploy fails.
	if err := RefreshPinnedChartLocks(cmdCtx, plan, nil); err != nil {
		return err
	}

	cmdCtx.Info(fmt.Sprintf("Pinned %s/%s to %s across %d references (was %s).",
		result.Tenant, result.Environment, plan.Target, len(plan.Changes()), orNone(plan.Previous)))
	cmdCtx.Info("Nothing is deployed yet: run `erun terraform apply` and `erun deploy` to realize it.")
	return nil
}

// resolvePinTarget refuses an unpublished version, which would only fail later at terraform init or chart pull.
func resolvePinTarget(ctx context.Context, cmdCtx core.Context, result config.OpenResult, request Request, projectRoot string) (string, error) {
	if request.Revert {
		previous, ok := PinPrevious(projectRoot, result.Tenant, result.Environment)
		if !ok {
			return "", fmt.Errorf("no previous pin recorded for %s/%s — nothing to revert to", result.Tenant, result.Environment)
		}
		cmdCtx.Trace("reverting to the version recorded before the last re-pin: " + previous)
		return previous, nil
	}
	explicit := strings.TrimSpace(request.Version)
	if explicit != "" && request.Latest {
		return "", fmt.Errorf("--version and --latest both name a target; pass one")
	}
	versions, err := resolvePinRegistryVersions(ctx)
	if err != nil {
		// An explicit target does not fail closed on an unreadable registry.
		if explicit == "" {
			return "", fmt.Errorf("could not read the published erun versions to resolve the latest: %w", err)
		}
		cmdCtx.Trace("could not read the published versions, so " + explicit + " is pinned unverified: " + err.Error())
		return explicit, nil
	}
	if explicit == "" {
		if strings.TrimSpace(versions.LatestStable) == "" {
			return "", fmt.Errorf("no published stable release was found to pin to")
		}
		cmdCtx.Trace("resolved the latest published stable release: " + versions.LatestStable)
		return versions.LatestStable, nil
	}
	if err := verifyPinTargetPublished(explicit, versions); err != nil {
		return "", err
	}
	return explicit, nil
}

// verifyPinTargetPublished refuses a target the registry lacks. An empty listing means "cannot check".
func verifyPinTargetPublished(target string, versions model.RuntimeRegistryVersions) error {
	wanted := strings.TrimPrefix(strings.TrimSpace(target), "v")
	if len(versions.Tags) == 0 {
		return nil
	}
	for _, tag := range versions.Tags {
		if strings.TrimPrefix(strings.TrimSpace(tag), "v") == wanted {
			return nil
		}
	}
	return fmt.Errorf("erun version %s is not published in %s — pin to a released version (see `erun pin --list`)", target, versions.Image)
}

func resolvePinRegistryVersions(ctx context.Context) (model.RuntimeRegistryVersions, error) {
	return registry.ResolveDefaultRuntimeRegistryVersions(ctx)
}

// resolvePinProjectRoot prefers the env's own repo, then a sibling env of the same tenant,
// then the cwd; viaCwdFallback reports the last case so the plan can say it is unverified.
func resolvePinProjectRoot(result config.OpenResult, listEnvConfigs func(string) ([]config.EnvConfig, error), findProjectRoot projectroot.ProjectFinderFunc) (string, bool, error) {
	if path := strings.TrimSpace(result.RepoPath); path != "" && !result.RemoteRepo() {
		return path, false, nil
	}
	if listEnvConfigs != nil {
		if envs, err := listEnvConfigs(result.Tenant); err == nil {
			if root, ok := repopath.TenantLocalCheckoutRoot(envs); ok {
				return root, false, nil
			}
		}
	}
	if findProjectRoot != nil {
		if _, root, err := findProjectRoot(); err == nil && strings.TrimSpace(root) != "" {
			return root, true, nil
		}
	}
	return "", false, fmt.Errorf("%s/%s has no local checkout of its repo on this machine, and no other %s environment does either — pin rewrites files in that checkout, so run it from a machine (or shell) that has the tenant repo checked out",
		result.Tenant, result.Environment, result.Tenant)
}

// savePinnedEnvConfig persists only fields the plan has sites for; skipped
// tenant-owned values must stay untouched.
func savePinnedEnvConfig(result config.OpenResult, plan model.PinPlan, saveEnvConfig func(string, config.EnvConfig) error) error {
	if saveEnvConfig == nil {
		return nil
	}
	updated, changed := ApplyPinnedEnvConfig(result.EnvConfig, plan)
	if !changed {
		return nil
	}
	return saveEnvConfig(result.Tenant, updated)
}

// tracePinPlan renders every site's old→new value, on real runs too.
func tracePinPlan(cmdCtx core.Context, plan model.PinPlan) {
	cmdCtx.Trace(fmt.Sprintf("pin %s/%s -> %s (project root %s)", plan.Tenant, plan.Environment, plan.Target, plan.ProjectRoot))
	if plan.ProjectRootNote != "" {
		cmdCtx.Trace("  " + plan.ProjectRootNote)
	}
	if note := plan.BaseFreshnessNote(); note != "" {
		cmdCtx.Trace("  " + note)
	}
	for _, site := range plan.Sites {
		state := "change"
		if site.Aligned() {
			state = "already"
		}
		cmdCtx.Trace(fmt.Sprintf("  %s %s %s: %s -> %s", state, site.Kind, pinSiteLabel(site), orNone(site.Current), site.Target))
	}
	for _, note := range plan.Skipped {
		cmdCtx.Trace("  skipped: " + note)
	}
}

func pinSiteLabel(site model.PinSite) string {
	if strings.TrimSpace(site.Path) == "" {
		return site.Detail
	}
	if strings.TrimSpace(site.Detail) == "" {
		return site.Path
	}
	return site.Path + " (" + site.Detail + ")"
}
