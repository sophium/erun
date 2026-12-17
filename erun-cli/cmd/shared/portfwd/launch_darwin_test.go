package portfwd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A new session alone leaves the listener in the desktop's Dock coalition.
func TestDesktopForwardStartsUnderLaunchd(t *testing.T) {
	dir := t.TempDir()
	stub := filepath.Join(dir, "kubectl")
	script := `#!/bin/sh
printf '%s %s %s %s\n' "$PPID" "$$" "$KUBECONFIG" "$1"
exec /bin/sleep 30
`
	if err := os.WriteFile(stub, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("ERUN_KUBECTL_BIN", stub)
	t.Setenv("__CFBundleIdentifier", "com.sophium.erun")
	t.Setenv("KUBECONFIG", "config with spaces")
	logPath := filepath.Join(dir, "forward.log")
	if err := os.WriteFile(logPath, []byte("prior\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	proc, err := LaunchKubectl(logPath, []string{"context & args"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = proc.Kill() }()
	want := fmt.Sprintf("prior\n1 %d config with spaces context & args", proc.Pid)
	deadline := time.Now().Add(5 * time.Second)
	for {
		data, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != "prior\n" || time.Now().After(deadline) {
			if strings.TrimSpace(string(data)) != want {
				t.Fatalf("want launchd-owned forward %q, got %q", want, data)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDesktopForwardReportsExecFailure(t *testing.T) {
	dir := t.TempDir()
	stub := filepath.Join(dir, "kubectl")
	if err := os.WriteFile(stub, []byte("#!/nonexistent/erun-test-interpreter\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("ERUN_KUBECTL_BIN", stub)
	t.Setenv("__CFBundleIdentifier", "com.sophium.erun")
	proc, err := LaunchKubectl(filepath.Join(dir, "forward.log"), nil)
	if err == nil || !strings.Contains(err.Error(), "start kubectl:") || proc != nil {
		t.Fatalf("expected kubectl exec failure, got %v, %v", proc, err)
	}
}
