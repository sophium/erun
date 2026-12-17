package portfwd

import (
	"os"
	"os/exec"

	"github.com/sophium/erun/erun-common/base/core"
)

// LaunchKubectl starts a shared listener and returns the PID used by the forward record.
func LaunchKubectl(logPath string, args []string) (*os.Process, error) {
	logFile, err := OpenPortForwardLog(logPath)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = logFile.Close()
	}()

	cmd := core.Command("kubectl", args...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	detachBackgroundProcess(cmd)
	return startForward(cmd, logPath)
}

func startDetached(cmd *exec.Cmd) (*os.Process, error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd.Process, nil
}
