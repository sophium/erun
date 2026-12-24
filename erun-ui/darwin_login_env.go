//go:build darwin

package main

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-ui/internal/commandtrace"
)

// Finder/Dock launches get launchd's minimal env (no PATH entries, KUBECONFIG, AWS_*).
var loginEnvOnce sync.Once

// importLoginShellEnv imports an allowlist so curated runtime variables (LANG, HOME) are not stomped.
func importLoginShellEnv() {
	loginEnvOnce.Do(func() {
		if os.Getenv("ERUN_IMPORT_LOGIN_SHELL") != "1" {
			extendDesktopPath()
			return
		}
		shell := strings.TrimSpace(os.Getenv("SHELL"))
		if shell == "" {
			shell = "/bin/sh"
		}
		// `-ilc` so zsh sources ~/.zshrc, where PATH and KUBECONFIG are usually exported.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		commandtrace.Command(shell, "-ilc", "/usr/bin/env")
		cmd := exec.CommandContext(ctx, shell, "-ilc", "/usr/bin/env")
		core.DetachEnvironmentJobChild(cmd)
		core.BoundCommandWait(cmd)
		cmd.Cancel = func() error { return core.SignalEnvironmentJobProcessGroup(cmd.Process.Pid, "KILL") }
		output, err := cmd.Output()
		if err != nil {
			return
		}
		scanner := bufio.NewScanner(strings.NewReader(string(output)))
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			idx := strings.IndexByte(line, '=')
			if idx <= 0 {
				continue
			}
			key := line[:idx]
			if !loginEnvKeyAllowed(key) {
				continue
			}
			value := line[idx+1:]
			if value == "" {
				continue
			}
			_ = os.Setenv(key, value)
		}
	})
}

func loginEnvKeyAllowed(key string) bool {
	switch key {
	case "PATH",
		"KUBECONFIG",
		"AWS_PROFILE",
		"AWS_DEFAULT_PROFILE",
		"AWS_CONFIG_FILE",
		"AWS_SHARED_CREDENTIALS_FILE",
		"AWS_REGION",
		"AWS_DEFAULT_REGION",
		"HELM_DRIVER",
		"DOCKER_HOST",
		"DOCKER_CONFIG":
		return true
	}
	return false
}

// Keep inherited values first. Finder supplies a minimal PATH, so include
// standard package manager directories without running user startup scripts.
func extendDesktopPath() {
	paths := filepath.SplitList(os.Getenv("PATH"))
	for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin", "/opt/local/bin"} {
		if info, err := os.Stat(dir); err == nil && info.IsDir() && !slices.Contains(paths, dir) {
			paths = append(paths, dir)
		}
	}
	_ = os.Setenv("PATH", strings.Join(paths, string(os.PathListSeparator)))
}
