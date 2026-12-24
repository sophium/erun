package envcall

import (
	"context"
	"fmt"
	"time"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/command/lifecycle/reconnect"
	"github.com/sophium/erun/erun-common/primitive/open/resolve"
)

// mcpChannelReattachTimeout covers a port-forward dial plus readiness check, not a cold start.
const mcpChannelReattachTimeout = 60 * time.Second

// ReattachEnvironmentMCPChannel runs the `erun open --reconnect` path, which refuses
// rather than restarting a deliberately stopped environment.
func ReattachEnvironmentMCPChannel(commandCtx core.Context, tenant, environment string) error {
	if commandCtx.DryRun {
		return fmt.Errorf("cannot reattach in dry-run mode")
	}
	ctx, cancel := context.WithTimeout(commandCtx.OperationContext(), mcpChannelReattachTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	commandCtx.Parent = ctx
	commandCtx.Trace(fmt.Sprintf("mcp: %s/%s channel unreachable, reattaching with `erun open --reconnect`", tenant, environment))
	commandCtx.TraceCommand("", "erun", "open", tenant, environment, "--reconnect", "--no-shell", "--no-alias-prompt")
	target, err := resolve.ResolveOpen(config.ConfigStore{}, model.OpenParams{Tenant: tenant, Environment: environment, Command: "erun open"})
	if err == nil {
		err = reconnect.Run(commandCtx, target)
	}
	if err != nil {
		return fmt.Errorf("reattach %s/%s: %w", tenant, environment, err)
	}
	return nil
}
