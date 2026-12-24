package sshd

import (
	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/primitive/open/sshdlink"
)

type SSHDLocalConfigWriter func(config.OpenResult) (sshdlink.SSHDLocalConfigResult, error)
