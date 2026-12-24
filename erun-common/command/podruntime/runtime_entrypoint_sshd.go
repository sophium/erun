package podruntime

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sophium/erun/erun-common/base/model"

	"github.com/sophium/erun/erun-common/infra/remoteinit"

	"github.com/sophium/erun/erun-common/base/core"
)

// sshd listens on loopback only; the activity ssh-proxy in front of it is what the chart exposes.
const runtimeSSHDPort = "17023"

func (b runtimeBoot) sshdProxyPort() string {
	return b.getOr("ERUN_SSHD_PORT", "17022")
}

func describeRuntimeSSHD(boot runtimeBoot) string {
	if !boot.flag("ERUN_SSHD_ENABLED") {
		return ""
	}
	return "start sshd on 127.0.0.1:" + runtimeSSHDPort + " behind the activity ssh-proxy on 0.0.0.0:" + boot.sshdProxyPort()
}

// Pid files survive the pod but pids recycle, so a pid is trusted only when /proc shows
// the expected program.
func startRuntimeSSHD(ctx core.Context, boot runtimeBoot, supervisor *runtimeSupervisor) error {
	sshdDir := boot.path(".sshd")
	hostKeyDir := filepath.Join(sshdDir, "host_keys")
	for _, dir := range []string{boot.path(".ssh"), hostKeyDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	for _, dir := range []string{boot.path(".ssh"), sshdDir, hostKeyDir} {
		_ = os.Chmod(dir, 0o700)
	}
	pidFile := filepath.Join(sshdDir, "sshd.pid")
	if !runtimePIDFileRunning(boot.procRoot, pidFile, "sshd") {
		_ = os.Remove(pidFile)
		if _, err := os.Stat(filepath.Join(hostKeyDir, "ssh_host_ed25519_key")); os.IsNotExist(err) {
			ctx.TraceCommand("", "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", filepath.Join(hostKeyDir, "ssh_host_ed25519_key"))
		}
		if err := launchRuntimeSSHD(boot, sshdDir, hostKeyDir, pidFile, supervisor); err != nil {
			return err
		}
	}
	return startRuntimeSSHProxy(boot, sshdDir, supervisor)
}

func launchRuntimeSSHD(boot runtimeBoot, sshdDir, hostKeyDir, pidFile string, supervisor *runtimeSupervisor) error {
	hostKey := filepath.Join(hostKeyDir, "ssh_host_ed25519_key")
	if _, err := os.Stat(hostKey); err != nil {
		if err := remoteinit.GenerateSSHKey(hostKey, false); err != nil {
			return fmt.Errorf("generate the sshd host key: %w", err)
		}
	}
	_ = os.Chmod(hostKey, 0o600)
	_ = os.Chmod(hostKey+".pub", 0o644)

	authorizedKeys := boot.path(".ssh", "authorized_keys")
	configFile := filepath.Join(sshdDir, "sshd_config")
	config := strings.Join([]string{
		"Port " + runtimeSSHDPort,
		"ListenAddress 127.0.0.1",
		"HostKey " + hostKey,
		"AuthorizedKeysFile " + authorizedKeys,
		"PasswordAuthentication no",
		"KbdInteractiveAuthentication no",
		"ChallengeResponseAuthentication no",
		"PubkeyAuthentication yes",
		"StrictModes no",
		"PermitRootLogin no",
		"UsePAM no",
		"PidFile " + pidFile,
		"PrintMotd no",
		"Subsystem sftp internal-sftp",
	}, "\n") + "\n"
	if err := os.WriteFile(configFile, []byte(config), 0o600); err != nil {
		return err
	}
	if err := touchRuntimeFile(authorizedKeys, 0o600); err != nil {
		return err
	}
	// sshd daemonises; the init loop reaps its per-connection children.
	return supervisor.run(core.Command(boot.sshdPath, "-f", configFile, "-E", filepath.Join(sshdDir, "sshd.log")))
}

func startRuntimeSSHProxy(boot runtimeBoot, sshdDir string, supervisor *runtimeSupervisor) error {
	pidFile := filepath.Join(sshdDir, "ssh-proxy.pid")
	if runtimePIDFileRunning(boot.procRoot, pidFile, "ssh-proxy") {
		return nil
	}
	_ = os.Remove(pidFile)
	log, err := os.OpenFile(filepath.Join(sshdDir, "ssh-proxy.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	threshold := boot.getOr("ERUN_IDLE_TRAFFIC_BYTES", "0")
	params := model.SSHProxyParams{Tenant: boot.tenant(), Environment: boot.environment(), ListenAddress: "0.0.0.0:" + boot.sshdProxyPort(), TargetAddress: "127.0.0.1:" + runtimeSSHDPort}
	supervisor.ctx.TraceCommand("", boot.erunPath, "activity", "ssh-proxy", "--tenant", params.Tenant, "--environment", params.Environment, "--listen", params.ListenAddress, "--target", params.TargetAddress, "--idle-traffic-bytes", threshold)
	params.IdleTrafficBytes, err = strconv.ParseInt(threshold, 0, 64)
	if err != nil {
		_ = log.Close()
		return fmt.Errorf("invalid idle traffic threshold: %w", err)
	}
	// A legacy PID file can identify a surviving external proxy. Never write
	// the init PID there, since a caller signalling it would kill the pod.
	supervisor.goLoop(func() bool {
		defer func() { _ = log.Close() }()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			select {
			case <-supervisor.done:
				cancel()
			case <-ctx.Done():
			}
		}()
		if err := RunSSHProxy(ctx, params); err != nil {
			_, _ = fmt.Fprintln(log, err)
		}
		return false
	})
	return nil
}

func runtimePIDFileRunning(procRoot, pidFile, want string) bool {
	data, err := os.ReadFile(pidFile)
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return false
	}
	cmdline, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "cmdline"))
	if err != nil {
		return false
	}
	return strings.Contains(strings.ReplaceAll(string(cmdline), "\x00", " "), want)
}

func touchRuntimeFile(path string, mode os.FileMode) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}
