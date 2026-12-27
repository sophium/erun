package mcp

import (
	"context"

	"github.com/sophium/erun/cmd/shared"
	"github.com/sophium/erun/cmd/shared/clicmd"
	"github.com/sophium/erun/cmd/shared/envcall"
	"github.com/sophium/erun/cmd/shared/envscope"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/command/inputs"
	"github.com/sophium/erun/erun-common/command/workspace"
	"github.com/sophium/erun/erun-common/infra/mcp"
	"github.com/spf13/cobra"
)

func newMCPProxyCmd(resolveOpen envscope.OpenResolver) *cobra.Command {
	var tenant, environment string
	cmd := &cobra.Command{
		Use:   "proxy",
		Short: "Bridge a stdio MCP client to an environment's MCP edge",
		Long: "Speak MCP on stdin/stdout and relay every message to an environment's MCP edge, " +
			"minting a fresh bearer for each request.\n\n" +
			"Point an MCP client at this command instead of writing a bearer into the client's " +
			"config. A client reads that config once at launch and cannot refresh a header, so a " +
			"token in it ages out mid-session and every tool for the environment fails at once; " +
			"nothing this command needs is a credential, so a session keeps working for as long as " +
			"it runs. Reaching the edge still requires the port-forward `erun open` establishes — " +
			"while it is down, each request is answered with a JSON-RPC error saying so rather than " +
			"a dead pipe.\n\n" +
			"stdout carries JSON-RPC and nothing else; every diagnostic goes to stderr.",
		Example: "  erun mcp proxy --tenant acme --environment dev\n" +
			"  claude --mcp-config '{\"mcpServers\":{\"acme-dev\":{\"type\":\"stdio\"," +
			"\"command\":\"erun\",\"args\":[\"mcp\",\"proxy\",\"--tenant\",\"acme\",\"--environment\",\"dev\"]}}}'",
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMCPProxyCommand(cmd.Context(), clicmd.CommandContext(cmd), resolveOpen, envscope.ScopedOpenParams(cmd.CommandPath(), tenant, environment))
		},
	}
	clicmd.AddDryRunFlag(cmd)
	addMCPEdgeScopeFlags(cmd, &tenant, &environment)
	return cmd
}

func runMCPProxyCommand(ctx context.Context, commandCtx core.Context, resolveOpen envscope.OpenResolver, params model.OpenParams) error {
	target, err := envcall.ResolveMCPEdgeTarget(commandCtx, resolveOpen, params)
	if err != nil {
		return err
	}

	commandCtx.TraceCommand("", "mcp", "proxy", target.Endpoint)
	if commandCtx.DryRun {
		return nil
	}

	return mcp.RunMCPStdioProxy(ctx, mcp.MCPStdioProxyParams{
		Endpoint:      target.Endpoint,
		MintToken:     envcall.McpEdgeTokenMinter(target),
		ClientVersion: shared.CurrentBuildInfo().Version,
		In:            commandCtx.Stdin,
		Out:           commandCtx.Stdout,
		Diagnostics:   commandCtx.Stderr,
		DescribeError: func(err error) string { return envcall.McpEdgeError(target, err).Error() },
		LocalTools: []mcp.MCPLocalTool{
			workspace.SyncLocalTool(resolveOpen, params),
			// Deprecated alias for one release.
			workspace.DeprecatedAlias(workspace.SyncLocalTool(resolveOpen, params), "workspace_sync", "sshd_sync"),
			inputs.UploadLocalTool(resolveOpen, params),
		},
	})
}
