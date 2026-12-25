package portfwd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/sophium/erun/erun-common/infra/kube"

	"github.com/sophium/erun/erun-common/base/core"
)

// The desktop selects the companion CLI before starting the application.
// Never use the GUI bundle itself as a long-lived listener or launchd job.
var helperExecutable = os.Executable

// ConfigureDesktopHelper must be called once before any forward is read or started.
func ConfigureDesktopHelper(resolve func() string) {
	helperExecutable = func() (string, error) {
		path, err := exec.LookPath(resolve())
		if err != nil {
			return "", err
		}
		return filepath.EvalSymlinks(path)
	}
}

// LaunchKubectl starts a shared listener and returns the PID used by the forward record.
func LaunchKubectl(logPath string, args []string) (*os.Process, error) {
	logFile, err := OpenPortForwardLog(logPath)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = logFile.Close()
	}()

	exe, err := helperExecutable()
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
	// The desktop can outlive a detached listener. Reap direct children when
	// they end. A launchd-owned process never passes through startDetached.
	go func() { _ = cmd.Wait() }()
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
	return runForwardSession(ctx, spec, local, remote)
}

func runForwardSession(ctx context.Context, spec kubectlPortForwardArgv, local, remote int) error {
	session, err := openForwardSession(ctx, spec, local, remote)
	if err != nil {
		return err
	}
	defer session.Stop()
	_, _ = fmt.Fprintf(os.Stdout, "Forwarding from 127.0.0.1:%d -> %d\n", local, remote)
	return <-session.Done
}

func openForwardSession(ctx context.Context, spec kubectlPortForwardArgv, local, remote int) (*kube.LibraryPortForwardSession, error) {
	kind, name, _ := strings.Cut(spec.Target, "/")
	var session *kube.LibraryPortForwardSession
	var err error
	switch kind {
	case "service":
		session, err = kube.LibraryStartServiceForward(ctx, spec.Context, spec.Namespace, name, local, remote)
	case "deployment":
		session, err = kube.LibraryStartDeploymentPortForward(ctx, spec.Context, spec.Namespace, name, local, remote)
	default:
		return nil, fmt.Errorf("invalid forward target")
	}
	return session, err
}
