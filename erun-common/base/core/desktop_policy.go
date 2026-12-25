package core

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
)

var desktopPolicy atomic.Bool

// EnableDesktopPolicy protects background reads in the shared command factories.
// Interactive sessions, user jobs and builds have separate launch contracts.
func EnableDesktopPolicy() { desktopPolicy.Store(true) }

func checkDesktopUtility(cmd *exec.Cmd, name string, args []string) *exec.Cmd {
	if !desktopPolicy.Load() {
		return cmd
	}
	tool := strings.TrimSuffix(filepath.Base(name), ".exe")
	if HasBinaryOverride(tool) {
		return cmd
	}
	switch tool {
	case "ssh", "gh", "pbcopy", "pbpaste", "ioreg":
	case "git":
		if !desktopGitRead(args) {
			return cmd
		}
	default:
		return cmd
	}
	cmd.Err = fmt.Errorf("desktop requires native %s support for this operation, set ERUN_%s_BIN to explicitly select a utility", tool, strings.ToUpper(tool))
	return cmd
}

func desktopGitRead(args []string) bool {
	for len(args) >= 2 && args[0] == "-C" {
		args = args[2:]
	}
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "rev-parse", "rev-list", "check-ignore", "symbolic-ref", "merge-base", "ls-files":
		return true
	default:
		return false
	}
}

// DesktopPolicyEnabled identifies the desktop process, including its background workers.
func DesktopPolicyEnabled() bool { return desktopPolicy.Load() }
