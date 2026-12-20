package portfwd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/sophium/erun/erun-common/infra/kube"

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

	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := core.Command(exe, append([]string{ForwardHelper}, args...)...)
	if core.HasBinaryOverride("kubectl") {
		cmd = core.Command("kubectl", args...)
	}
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

// ForwardHelper identifies the detached erun process that owns a listener after open exits.
const ForwardHelper = "__erun-port-forward"

func RunForward(ctx context.Context, args []string) error {
	spec, ok := parseKubectlPortForwardArgv(append([]string{"kubectl"}, args...))
	if !ok || spec.Namespace == "" || spec.Address != "127.0.0.1" {
		return fmt.Errorf("invalid local forward")
	}
	var local, remote int
	if _, e := fmt.Sscanf(spec.PortPair, "%d:%d", &local, &remote); e != nil || local <= 0 || local > 65535 || remote <= 0 || remote > 65535 {
		return fmt.Errorf("invalid ports")
	}
	kind, name, _ := strings.Cut(spec.Target, "/")
	var session *kube.LibraryPortForwardSession
	var err error
	switch kind {
	case "service":
		session, err = kube.LibraryStartServiceForward(ctx, spec.Context, spec.Namespace, name, local, remote)
	case "deployment":
		session, err = kube.LibraryStartDeploymentPortForward(ctx, spec.Context, spec.Namespace, name, local, remote)
	default:
		return fmt.Errorf("invalid forward target")
	}
	if err != nil {
		return err
	}
	defer session.Stop()
	fmt.Fprintf(os.Stdout, "Forwarding from 127.0.0.1:%d -> %d\n", local, remote)
	return <-session.Done
}
