//go:build !windows

package portfwd

import (
	"os/exec"

	"strings"
	"syscall"

	"github.com/shirou/gopsutil/v4/process"
)

// detachBackgroundProcess starts a port-forward in its own session so it survives
// `erun open` exiting; Setpgid alone would not.
func detachBackgroundProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func isPortForwardProcess(pid int) bool {
	args, ok := readProcessArgv(pid)
	if !ok {
		return false
	}
	_, ok = parseKubectlPortForwardArgv(args)
	return ok
}

func IsSSHDActivityProxyProcess(pid int) bool {
	args, ok := readProcessArgv(pid)
	return ok && strings.Contains(strings.Join(args, " "), "activity ssh-proxy")
}

func kubectlPortForwardProcessIDs() []int {
	ids, err := process.Pids()
	if err != nil {
		return nil
	}
	var pids []int
	for _, pid := range ids {
		if isPortForwardProcess(int(pid)) {
			pids = append(pids, int(pid))
		}
	}
	return pids
}
