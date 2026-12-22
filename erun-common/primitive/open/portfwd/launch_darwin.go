package portfwd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// setsid leaves kubectl in the GUI app's coalition. Give desktop forwards their
// own one-shot launchd job so they survive Quit without keeping the Dock tile active.
const (
	forwardArgv0   = "erun-kubectl-forward"
	handoffTimeout = 10 * time.Second
)

type forwardLaunch struct {
	Path string
	Args []string
	Env  []string
	Dir  string
}

func startForward(cmd *exec.Cmd, logPath string) (*os.Process, error) {
	if os.Getenv("__CFBundleIdentifier") != "com.sophium.erun" {
		return startDetached(cmd)
	}
	if cmd.Err != nil {
		return nil, cmd.Err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	// A short private path fits sockaddr_un even with a long macOS TMPDIR.
	dir, err := os.MkdirTemp("/tmp", "erun-fwd-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	socket := filepath.Join(dir, "start")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return nil, err
	}
	defer func() { _ = listener.Close() }()
	if err = bootstrapForward(dir, socket, logPath); err != nil {
		return nil, err
	}
	if err = listener.SetDeadline(time.Now().Add(handoffTimeout)); err != nil {
		return nil, err
	}
	conn, err := listener.AcceptUnix()
	if err != nil {
		return nil, fmt.Errorf("waiting for macOS to start kubectl: %w", err)
	}
	defer func() { _ = conn.Close() }()
	return handOff(conn, forwardLaunch{Path: cmd.Path, Args: cmd.Args, Env: cmd.Environ(), Dir: cwd})
}

// Only the private socket path is passed to the executable. Kube credentials
// and the calling shell's environment never enter a plist or process listing.
func bootstrapForward(dir, socket, logPath string) error {
	exe, err := helperExecutable()
	if err != nil {
		return err
	}
	logPath, err = filepath.Abs(logPath)
	if err != nil {
		return err
	}
	plist := fmt.Sprintf(`<plist version="1.0"><dict>
 <key>Label</key><string>com.sophium.%s</string>
 <key>Program</key><string>%s</string>
 <key>ProgramArguments</key><array><string>%s</string><string>%s</string></array>
 <key>StandardOutPath</key><string>%s</string>
 <key>StandardErrorPath</key><string>%s</string>
 <key>RunAtLoad</key><true/>
 <key>LaunchOnlyOnce</key><true/>
</dict></plist>`, filepath.Base(dir), html.EscapeString(exe), forwardArgv0, socket, html.EscapeString(logPath), html.EscapeString(logPath))
	path := filepath.Join(dir, "forward.plist")
	if err = os.WriteFile(path, []byte(plist), 0o600); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), handoffTimeout)
	defer cancel()
	output, err := exec.CommandContext(ctx, "/bin/launchctl", "bootstrap", fmt.Sprintf("gui/%d", os.Getuid()), path).CombinedOutput()
	if err != nil {
		return fmt.Errorf("start macOS port forward: %w: %s", err, output)
	}
	return nil
}

func handOff(conn *net.UnixConn, launch forwardLaunch) (*os.Process, error) {
	if err := conn.SetDeadline(time.Now().Add(handoffTimeout)); err != nil {
		return nil, err
	}
	if err := json.NewEncoder(conn).Encode(launch); err != nil {
		return nil, err
	}
	var pid int
	decoder := json.NewDecoder(conn)
	if err := decoder.Decode(&pid); err != nil {
		return nil, err
	}
	// Exec closes the socket on success. A failed exec sends its diagnostic first.
	var failure string
	if err := decoder.Decode(&failure); err != io.EOF {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("start kubectl: %s", failure)
	}
	if pid <= 1 {
		return nil, fmt.Errorf("invalid kubectl PID %d", pid)
	}
	return os.FindProcess(pid)
}

// launchd supplies a private argv[0]. Replace this process, keeping its PID for
// the existing adoption, health checks and explicit stop paths.
func init() {
	if len(os.Args) != 2 || os.Args[0] != forwardArgv0 || os.Getppid() != 1 || os.Getuid() != os.Geteuid() {
		return
	}
	if err := execForward(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func execForward(socket string) error {
	conn, err := net.DialTimeout("unix", socket, handoffTimeout)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if err = conn.SetDeadline(time.Now().Add(handoffTimeout)); err != nil {
		return err
	}
	var launch forwardLaunch
	if err = json.NewDecoder(conn).Decode(&launch); err != nil {
		return err
	}
	encoder := json.NewEncoder(conn)
	if err = encoder.Encode(os.Getpid()); err != nil {
		return err
	}
	if err = os.Chdir(launch.Dir); err == nil {
		err = syscall.Exec(launch.Path, launch.Args, launch.Env)
	}
	if sendErr := encoder.Encode(err.Error()); sendErr != nil {
		return errors.Join(err, sendErr)
	}
	return err
}
