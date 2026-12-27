package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/config/localports"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/command/inputs"
	"github.com/sophium/erun/erun-common/command/workspace"
	"github.com/sophium/erun/erun-common/infra/mcp"
	"github.com/sophium/erun/erun-common/infra/mcpauth"
	"github.com/sophium/erun/erun-common/primitive/open/resolve"
)

func runDesktopProxy(args []string) error {
	flags := flag.NewFlagSet("mcp proxy", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var params model.OpenParams
	flags.StringVar(&params.Tenant, "tenant", "", "")
	flags.StringVar(&params.Environment, "environment", "", "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || params.Tenant == "" || params.Environment == "" {
		return fmt.Errorf("MCP proxy requires a tenant and environment")
	}
	open := func(p model.OpenParams) (config.OpenResult, error) {
		return resolve.ResolveOpen(config.ConfigStore{}, p)
	}
	result, err := open(params)
	if err != nil {
		return err
	}
	port := localports.MCPPortForResult(result)
	if port <= 0 || !result.EnvConfig.HasPod() {
		return fmt.Errorf("no MCP edge for %s/%s", result.Tenant, result.Environment)
	}
	syncTool := workspace.SyncLocalTool(open, params)
	return mcp.RunMCPStdioProxy(context.Background(), mcp.MCPStdioProxyParams{
		Endpoint: mcp.MCPLocalEndpoint(port),
		MintToken: func() (string, error) {
			return mcpauth.MintDesktopMCPToken(core.DefaultDesktopIdentityDir(), result.Tenant, result.Environment, time.Now())
		},
		ClientVersion: currentBuildInfo().Version, In: os.Stdin, Out: os.Stdout, Diagnostics: os.Stderr,
		LocalTools: []mcp.MCPLocalTool{syncTool, workspace.DeprecatedAlias(syncTool, "workspace_sync", "sshd_sync"), inputs.UploadLocalTool(open, params)},
	})
}
