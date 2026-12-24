package pin

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/sophium/erun/cmd/shared/clicmd"
	"github.com/sophium/erun/cmd/shared/opentarget"
	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/base/seam/projectroot"
	"github.com/sophium/erun/erun-common/command/lifecycle/pin"
	"github.com/sophium/erun/erun-common/infra/registry"
	"github.com/spf13/cobra"
)

// NewPinCmd re-pins every recorded erun version for an environment. It only edits
// sources; terraform apply and deploy stay separate steps.
func NewPinCmd(prepareContext func(core.Context) core.Context, resolveOpen func(model.OpenParams) (config.OpenResult, error), saveEnvConfig func(string, config.EnvConfig) error, listEnvConfigs func(string) ([]config.EnvConfig, error), findProjectRoot projectroot.ProjectFinderFunc) *cobra.Command {
	var version string
	var latest, revert, list bool
	target := model.OpenParams{}

	cmd := &cobra.Command{
		Use:   "pin [TENANT] [ENVIRONMENT]",
		Short: "Re-pin every erun version reference for an environment",
		Long: "Re-pin every erun version reference for an environment: the Terraform module refs, " +
			"an erun image reference set directly in Terraform variables (e.g. the cluster-edge " +
			"module's dns01_webhook_image), each umbrella chart's erun dependencies, the build-env " +
			"image tag, a stated runtime chart or runtime image naming erun's own stock release, " +
			"and the environment's own runtime version when that environment runs erun's own runtime image.\n\n" +
			"Idempotent, and a no-op once aligned. It rewrites the source of truth only — realizing " +
			"the new version (terraform apply, deploy) stays a separate explicit step.",
		Example: "  erun pin --list\n  erun pin acme dev --dry-run\n  erun pin acme dev --version 1.0.175\n  erun pin acme dev --revert",
		Args:    cobra.MaximumNArgs(2),

		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := clicmd.CommandContext(cmd)
			if prepareContext != nil {
				ctx = prepareContext(ctx)
			}
			// --list reads only the registry, so it must work without a resolvable tenant.
			if list {
				return runPinListCommand(cmd.Context(), ctx)
			}
			params, err := opentarget.ResolveOpenParams(cmd.CommandPath(), args, target)
			if err != nil {
				return err
			}
			result, err := resolveOpen(params)
			if err != nil {
				return err
			}
			plan, err := pin.Run(cmd.Context(), ctx, result, pin.Request{
				Version: version,
				Latest:  latest,
				Revert:  revert,
			}, saveEnvConfig, listEnvConfigs, findProjectRoot)
			if err != nil {
				return err
			}
			if ctx.DryRun && !plan.Aligned() {
				return nil
			}
			return ctx.WriteResult(plan)
		},
	}
	clicmd.AddDryRunFlag(cmd)
	cmd.Flags().StringVar(&target.Tenant, "tenant", "", "Re-pin a specific tenant")
	cmd.Flags().StringVar(&target.Environment, "environment", "", "Re-pin a specific environment")
	cmd.Flags().StringVar(&version, "version", "", "Pin to this erun version")
	cmd.Flags().BoolVar(&latest, "latest", false, "Pin to the latest published stable release")
	cmd.Flags().BoolVar(&revert, "revert", false, "Pin back to the version recorded before the last re-pin")
	cmd.Flags().BoolVar(&list, "list", false, "List the published erun versions available to pin to")
	return cmd
}

// runPinListCommand lists published versions; it needs no tenant, environment, or project root.
func runPinListCommand(ctx context.Context, cmdCtx core.Context) error {
	versions, err := registry.ResolveDefaultRuntimeRegistryVersions(ctx)
	if err != nil {
		return err
	}
	available := slices.Clone(versions.Tags)
	slices.Sort(available)
	slices.Reverse(available)
	cmdCtx.Info(fmt.Sprintf("latest stable: %s", orNone(versions.LatestStable)))
	cmdCtx.Info(fmt.Sprintf("latest snapshot: %s", orNone(versions.LatestSnapshot)))
	for _, tag := range available {
		cmdCtx.Info("  " + tag)
	}
	return cmdCtx.WriteResult(versions)
}

func orNone(value string) string {
	if strings.TrimSpace(value) == "" {
		return "(none published)"
	}
	return value
}
