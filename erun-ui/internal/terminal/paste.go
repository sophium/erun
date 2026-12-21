package terminal

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/config/runtimetarget"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/infra/cloud/shelllaunch"
	"github.com/sophium/erun/erun-common/infra/kube"
	"github.com/sophium/erun/erun-ui/internal/commandtrace"
)

const pastedFileDir = "/home/erun/.codex/attachments"

// maxPastedFileBytes caps a paste because the copy buffers the entire base64
// payload in memory; an unbounded paste could exhaust it.
const maxPastedFileBytes = 100 * 1024 * 1024

type PasteParams struct {
	Result   config.OpenResult
	Data     []byte
	MIMEType string
	Name     string
}

func checkPastedFileSize(data []byte) error {
	if len(data) == 0 {
		return fmt.Errorf("pasted file data is empty")
	}
	if len(data) > maxPastedFileBytes {
		return fmt.Errorf("pasted file is too large (%d bytes); the limit is %d bytes", len(data), maxPastedFileBytes)
	}
	return nil
}

// SavePastedFileToHost writes a file pasted into a session whose program runs on
// this machine, where there is no pod to copy it into, and returns its host path.
func SavePastedFileToHost(params PasteParams) (string, error) {
	return savePastedFileToDir(filepath.Join(os.TempDir(), "erun-pasted"), params, time.Now().UTC())
}

func savePastedFileToDir(dir string, params PasteParams, now time.Time) (string, error) {
	if err := checkPastedFileSize(params.Data); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("save pasted file on this machine: %w", err)
	}
	hostPath := filepath.Join(dir, pastedFileFilename(now, params.MIMEType, params.Name))
	if err := os.WriteFile(hostPath, params.Data, 0o600); err != nil {
		return "", fmt.Errorf("save pasted file on this machine: %w", err)
	}
	return hostPath, nil
}

func SavePastedFileToRuntime(params PasteParams) (string, error) {
	if err := checkPastedFileSize(params.Data); err != nil {
		return "", err
	}

	remoteDir := pastedFileRemoteDir()
	remotePath := path.Join(remoteDir, pastedFileFilename(time.Now().UTC(), params.MIMEType, params.Name))
	name, args, script := buildPastedFileCopyCommand(params.Result, remoteDir, remotePath)
	commandtrace.Command(name, args...)
	input := strings.NewReader(base64.StdEncoding.EncodeToString(params.Data))
	var output string
	var err error
	if core.HasBinaryOverride(name) {
		cmd := core.Command(name, args...)
		cmd.Stdin = input
		var raw []byte
		raw, err = cmd.CombinedOutput()
		output = string(raw)
	} else {
		req := shelllaunch.ShellLaunchParamsFromResult(params.Result)
		var stdout, stderr strings.Builder
		err = kube.LibraryExecInDeploymentStreams(context.Background(), req.KubernetesContext, req.Namespace,
			runtimetarget.RuntimeReleaseName(params.Result.Tenant), runtimetarget.DevopsComponentName,
			[]string{"/bin/sh", "-lc", script}, input, &stdout, &stderr, false)
		output = stdout.String() + stderr.String()
	}
	if err != nil {
		detail := strings.TrimSpace(output)
		if detail == "" {
			return "", fmt.Errorf("copy pasted file into runtime: %w", err)
		}
		return "", fmt.Errorf("copy pasted file into runtime: %w: %s", err, detail)
	}
	return remotePath, nil
}

func buildPastedFileCopyCommand(result config.OpenResult, remoteDir, remotePath string) (string, []string, string) {
	shellParams := shelllaunch.ShellLaunchParamsFromResult(result)
	release := runtimetarget.RuntimeReleaseName(result.Tenant)
	script := fmt.Sprintf("mkdir -p %s && base64 -d > %s", ShellQuote(remoteDir), ShellQuote(remotePath))

	args := make([]string, 0, 12)
	if context := strings.TrimSpace(shellParams.KubernetesContext); context != "" {
		args = append(args, "--context", context)
	}
	if namespace := strings.TrimSpace(shellParams.Namespace); namespace != "" {
		args = append(args, "--namespace", namespace)
	}
	args = append(args,
		"exec",
		"-i",
		"-c",
		runtimetarget.DevopsComponentName,
		"deployment/"+release,
		"--",
		"/bin/sh",
		"-lc",
		script,
	)
	return "kubectl", args, script
}

func pastedFileRemoteDir() string {
	return pastedFileDir
}

// pastedFileFilename keeps the sanitized clipboard name behind a collision-proof timestamp.
func pastedFileFilename(now time.Time, mimeType, name string) string {
	stamp := now.Format("20060102-150405.000000000")
	if sanitized := sanitizePastedFileName(name); sanitized != "" {
		return "paste-" + stamp + "-" + sanitized
	}
	return "paste-" + stamp + pastedFileExtension(mimeType)
}

// sanitizePastedFileName reduces a clipboard name to one path segment so
// path.Join with it cannot escape the staging dir.
func sanitizePastedFileName(name string) string {
	name = strings.TrimSpace(name)
	if i := strings.LastIndexAny(name, "/\\"); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return ""
	}
	return name
}

func pastedFileExtension(mimeType string) string {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "image/png":
		return ".png"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	}
	return ".bin"
}
