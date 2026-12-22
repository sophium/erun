package activity

import (
	"strings"

	"github.com/sophium/erun/erun-common/base/model"

	"github.com/sophium/erun/erun-common/command/podruntime"

	"github.com/spf13/cobra"
)

func newActivitySSHProxyCmd() *cobra.Command {
	var tenant string
	var environment string
	var listenAddress string
	var targetAddress string
	var idleTrafficBytes int64
	cmd := &cobra.Command{
		Use:    "ssh-proxy",
		Args:   cobra.NoArgs,
		Hidden: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateActivityTarget(strings.TrimSpace(tenant), strings.TrimSpace(environment)); err != nil {
				return err
			}
			return podruntime.RunSSHProxy(cmd.Context(), model.SSHProxyParams{
				Tenant:           tenant,
				Environment:      environment,
				ListenAddress:    listenAddress,
				TargetAddress:    targetAddress,
				IdleTrafficBytes: idleTrafficBytes,
			})
		},
	}
	addActivityTargetFlags(cmd, &tenant, &environment)
	cmd.Flags().StringVar(&listenAddress, "listen", "", "Proxy listen address")
	cmd.Flags().StringVar(&targetAddress, "target", "", "Proxy target address")
	cmd.Flags().Int64Var(&idleTrafficBytes, "idle-traffic-bytes", 0, "Idle traffic threshold in bytes")
	return cmd
}
