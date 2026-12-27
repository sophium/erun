package open

import (
	"fmt"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/core"
	sshknownhosts "github.com/sophium/erun/erun-common/base/sshknownhosts"
	"github.com/sophium/erun/erun-common/primitive/open/sshconn"
)

var ensureLocalSSHDKnownHostFunc = ensureLocalSSHDKnownHost

func ensureLocalSSHDKnownHost(ctx core.Context, result config.OpenResult) error {
	info := sshconn.SSHConnectionInfoForResult(result)
	ctx.TraceCommand("", "ssh-keyscan", "-p", fmt.Sprintf("%d", info.Port), info.Host)
	if ctx.DryRun {
		return nil
	}
	if _, err := sshknownhosts.UpsertDefaultKnownHost(info.HostAlias, info.Host, info.Port); err != nil {
		return fmt.Errorf("update local known_hosts: %w", err)
	}
	return nil
}
