package workspace

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/infra/mcp"
	"github.com/sophium/erun/erun-common/primitive/open/sshdlink"
)

// DeprecatedAlias keeps a retired tool name callable, saying so in its description.
func DeprecatedAlias(tool mcp.MCPLocalTool, retired, replacement string) mcp.MCPLocalTool {
	tool.Name = retired
	tool.Description = "Deprecated: use " + replacement + ". Retained for one release; this name will be removed."
	return tool
}

// SyncLocalTool is host-served because the mirror is on this host; the env
// resolves per call so a mid-session enable is picked up.
func SyncLocalTool(resolveOpen func(model.OpenParams) (config.OpenResult, error), params model.OpenParams) mcp.MCPLocalTool {
	return mcp.MCPLocalTool{
		Name: "sshd_sync",
		Description: "Run one workspace-sync pass for this environment: mirror the pod's git-visible worktree into the host review directory, delete what the pod no longer has, and deliver the pod's cross-built artifacts. " +
			"Runs on the host, where the mirror lives. Set preview to report what a pass would change without touching the mirror. Refuses, naming which, when the environment is not a remote-agent env, has workspace sync disabled, has no configured local path, or its SSH channel is down.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"preview":{"type":"boolean","description":"when true, report what one pass would change without changing it"}}}`),
		Call: func(ctx context.Context, arguments json.RawMessage) (string, error) {
			var call struct {
				Preview bool `json:"preview"`
			}
			if len(arguments) > 0 {
				if err := json.Unmarshal(arguments, &call); err != nil {
					return "", fmt.Errorf("read workspace_sync arguments: %w", err)
				}
			}
			result, err := resolveOpen(params)
			if err != nil {
				return "", err
			}
			syncParams, err := ResolveWorkspaceSyncParams(result, nil)
			if err != nil {
				return "", fmt.Errorf("workspace sync for %s/%s: %w", result.Tenant, result.Environment, err)
			}
			if err := WorkspaceSyncSSHReady(ctx, syncParams.HostAlias); err != nil {
				return "", fmt.Errorf("workspace sync for %s/%s: the SSH channel to the pod is not up (%s): %w", result.Tenant, result.Environment, syncParams.HostAlias, err)
			}
			pass := SyncWorkspaceOnce
			if call.Preview {
				pass = PreviewWorkspaceSync
			}
			synced, err := pass(ctx, syncParams)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("%s\n%s", sshdlink.SshdSyncSummary(call.Preview, synced), syncParams.RemotePath+" -> "+syncParams.LocalPath), nil
		},
	}
}
