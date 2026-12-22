package envops

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/command/workspace"
	"github.com/sophium/erun/erun-common/infra/cloud/shelllaunch"
	"github.com/sophium/erun/erun-common/infra/hostopen"
	"github.com/sophium/erun/erun-common/primitive/open/runtimeref"
	"github.com/sophium/erun/erun-ui/internal/commandtrace"
	"github.com/sophium/erun/erun-ui/internal/uimodel"
)

// hostOpenCommand passes the path as a discrete exec argument, never
// shell-interpolated: it can come from untrusted terminal output.
func hostOpenCommand(goos, target string) (string, []string, error) {
	switch goos {
	case "darwin":
		return "open", []string{target}, nil
	case "linux":
		return "xdg-open", []string{target}, nil
	case "windows":
		return "explorer", []string{target}, nil
	default:
		return "", nil, fmt.Errorf("opening host paths is unsupported on %s", goos)
	}
}

// hostRevealCommand opens the parent directory on Linux, which has no portable
// file-select primitive.
func hostRevealCommand(goos, target string) (string, []string, error) {
	switch goos {
	case "darwin":
		return "open", []string{"-R", target}, nil
	case "linux":
		return "xdg-open", []string{filepath.Dir(target)}, nil
	case "windows":
		return "explorer", []string{"/select,", target}, nil
	default:
		return "", nil, fmt.Errorf("revealing host paths is unsupported on %s", goos)
	}
}

// LaunchHostOpenerDetached is the production LaunchHostOpener seam. Release lets
// the opener outlive this process.
func LaunchHostOpenerDetached(executable string, args []string) error {
	commandtrace.Command(executable, args...)
	if handled, err := hostopen.File(executable, args); handled {
		return err
	}
	cmd := exec.Command(executable, args...)
	core.HideConsoleWindow(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open %s: %w", executable, err)
	}
	if cmd.Process != nil {
		_ = cmd.Process.Release()
	}
	return nil
}

// OpenHostPath opens a host path with the OS handler; pod paths must go through
// ResolveEnvironmentHostPath first.
func (s *Service) OpenHostPath(hostPath string) error {
	hostPath = strings.TrimSpace(hostPath)
	if hostPath == "" {
		return fmt.Errorf("path is required")
	}
	if _, err := os.Stat(hostPath); err != nil {
		return fmt.Errorf("%s: %w", hostPath, err)
	}
	executable, args, err := hostOpenCommand(runtime.GOOS, hostPath)
	if err != nil {
		return err
	}
	return s.d.LaunchHostOpener(executable, args)
}

// RevealHostPath opens the host file manager focused on the given path.
func (s *Service) RevealHostPath(hostPath string) error {
	hostPath = strings.TrimSpace(hostPath)
	if hostPath == "" {
		return fmt.Errorf("path is required")
	}
	if _, err := os.Stat(hostPath); err != nil {
		return fmt.Errorf("%s: %w", hostPath, err)
	}
	executable, args, err := hostRevealCommand(runtime.GOOS, hostPath)
	if err != nil {
		return err
	}
	return s.d.LaunchHostOpener(executable, args)
}

// HostPathResolution says whether a path printed by a host-side tab names a
// file on this machine.
type HostPathResolution struct {
	// Kind is "host" or "unresolved".
	Kind     string `json:"kind"`
	HostPath string `json:"hostPath,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// ResolveHostPath expands a leading ~ to this user's home and reports whether
// the path exists, so a link is offered only for a file that can open.
func (s *Service) ResolveHostPath(text string) (HostPathResolution, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return HostPathResolution{}, fmt.Errorf("path is required")
	}
	hostPath := text
	if rest, ok := homeRelative(text); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return HostPathResolution{Kind: "unresolved", Reason: fmt.Sprintf("this machine's home directory is unknown: %v", err)}, nil
		}
		hostPath = filepath.Join(home, filepath.FromSlash(rest))
	}
	if _, err := os.Stat(hostPath); err != nil {
		return HostPathResolution{Kind: "unresolved", Reason: hostPathMissingReason(hostPath, err)}, nil
	}
	return HostPathResolution{Kind: "host", HostPath: hostPath}, nil
}

func hostPathMissingReason(hostPath string, err error) string {
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Sprintf("%s does not exist on this machine", hostPath)
	}
	return fmt.Sprintf("%s cannot be opened: %v", hostPath, err)
}

// homeRelative returns the part of a "~" or "~/…" path after the home
// directory; "~user/…" names another user's home and is not expanded.
func homeRelative(p string) (string, bool) {
	switch {
	case p == "~":
		return "", true
	case strings.HasPrefix(p, "~/"):
		return strings.TrimPrefix(p, "~/"), true
	}
	return "", false
}

// PodPathResolution: a pod path must never resolve to a same-named host file;
// "unresolved" is the safe default.
type PodPathResolution struct {
	// Kind is "mirror", "artifact", or "unresolved".
	Kind     string `json:"kind"`
	HostPath string `json:"hostPath,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// ResolveEnvironmentHostPath maps a pod-side terminal path onto its host
// equivalent via the outputs mirror or host workspace, else unresolved.
func (s *Service) ResolveEnvironmentHostPath(selection uimodel.Selection, podPath string) (PodPathResolution, error) {
	selection = uimodel.NormalizeSelection(selection)
	podPath = strings.TrimSpace(podPath)
	if err := uimodel.ErrMissingTenantOrEnvironment("resolve environment host path", selection.Tenant, selection.Environment); err != nil {
		return PodPathResolution{}, err
	}
	if podPath == "" {
		return PodPathResolution{}, fmt.Errorf("path is required")
	}
	result, hostRoot, err := s.ResolveHostWorkspace(selection)
	if err != nil {
		return PodPathResolution{Kind: "unresolved", Reason: fmt.Sprint(err)}, nil
	}
	podPath = filepath.ToSlash(podPath)
	if rest, ok := homeRelative(podPath); ok {
		podPath = path.Join(runtimeref.RemoteHomeDir, rest)
	}
	cleanPodPath := path.Clean(podPath)
	if rel, ok := relUnderPodDir(cleanPodPath, core.DefaultRuntimeOutputsDir); ok {
		return resolveHostMirrorPath(
			"artifact",
			filepath.Join(hostRoot, workspace.WorkspaceSyncArtifactsSubdir, filepath.FromSlash(rel)),
			"no matching file has synced to this environment's outputs yet",
		), nil
	}
	podRoot := runtimeref.RemoteShellWorktreePath(shelllaunch.ShellLaunchParamsFromResult(result))
	if rel, ok := relUnderPodDir(cleanPodPath, podRoot); ok {
		return resolveHostMirrorPath(
			"mirror",
			filepath.Join(hostRoot, filepath.FromSlash(rel)),
			"this path has not synced to the host workspace yet",
		), nil
	}
	return PodPathResolution{
		Kind:   "unresolved",
		Reason: "this path is inside the environment's pod and has no host equivalent",
	}, nil
}

// Pod paths are always Linux, so POSIX rules apply.
func relUnderPodDir(podPath, dir string) (string, bool) {
	dir = path.Clean(dir)
	if podPath == dir {
		return "", true
	}
	prefix := dir + "/"
	if !strings.HasPrefix(podPath, prefix) {
		return "", false
	}
	return strings.TrimPrefix(podPath, prefix), true
}

func resolveHostMirrorPath(kind, hostPath, missingReason string) PodPathResolution {
	if _, err := os.Stat(hostPath); err != nil {
		return PodPathResolution{Kind: "unresolved", Reason: missingReason}
	}
	return PodPathResolution{Kind: kind, HostPath: hostPath}
}
