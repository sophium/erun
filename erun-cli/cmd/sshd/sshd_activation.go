package sshd

import (
	"fmt"

	"github.com/sophium/erun/cmd/shared/prompt"
	"github.com/sophium/erun/cmd/shared/textfmt"
	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/base/seam/runtimepod"
	"github.com/sophium/erun/erun-common/primitive/open/sshdlink"
)

func NewSSHDActivator(runRemoteCommand runtimepod.RemoteCommandRunnerFunc) sshdlink.SSHDActivator {
	return func(ctx core.Context, result config.OpenResult) error {
		if !result.EnvConfig.SSHD.Enabled {
			return nil
		}
		info, err := sshdlink.Activate(ctx, result, runRemoteCommand)
		if err != nil {
			return err
		}
		return emitSSHDConnectionInfo(ctx, info)
	}
}

// emitSSHDConnectionInfo prints connection details on a terminal only: under --no-shell
// stdout is eval'd, and stderr stays quiet by design.
func emitSSHDConnectionInfo(ctx core.Context, info model.SSHConnectionInfo) error {
	if ctx.Stdout == nil || !prompt.WriterIsTerminal(ctx.Stdout) {
		return nil
	}
	_, err := fmt.Fprintf(
		ctx.Stdout,
		"SSH:\n  host: %s\n  alias: %s\n  port: %d\n  user: %s\n  key: %s\n  workspace: %s\n",
		info.Host,
		info.HostAlias,
		info.Port,
		info.User,
		textfmt.ValueOrNone(info.PrivateKeyPath),
		info.WorkspacePath,
	)
	return err
}
