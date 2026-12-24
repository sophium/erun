//go:build !windows

package portfwd

import (
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"github.com/shirou/gopsutil/v4/process"
	"github.com/sophium/erun/erun-common/base/core"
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
	if core.HasBinaryOverride("ps") {
		return kubectlPortForwardProcessIDsOverride()
	}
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

func kubectlPortForwardProcessIDsOverride() []int {
	output, err := core.Command("ps", "-e", "-ww", "-o", "pid=", "-o", "command=").Output()
	if err != nil {
		return nil
	}
	var pids []int
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.Contains(line, "kubectl") || !strings.Contains(line, "port-forward") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		pids = append(pids, pid)
	}
	return pids
}
