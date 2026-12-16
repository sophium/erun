//go:build !darwin

package portfwd

import (
	"os"
	"os/exec"
)

func startForward(cmd *exec.Cmd, _ string) (*os.Process, error) {
	return startDetached(cmd)
}
