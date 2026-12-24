// Package hostopen uses native desktop handlers. A false handled result
// leaves the existing platform opener in charge of unsupported requests.
package hostopen

import (
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"

	"github.com/sophium/erun/erun-common/base/core"
)

func Browser(executable, raw string) (bool, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return true, fmt.Errorf("invalid sign-in URL")
	}
	if core.HasBinaryOverride(executable) {
		return false, nil
	}
	return browser(raw)
}

func Bundle(path string, args []string) (bool, error) {
	if runtime.GOOS != "darwin" || filepath.Ext(path) != ".app" || core.HasBinaryOverride("open") {
		return false, nil
	}
	return launchBundle(path, args)
}

// IDELink handles only erun's generated editor links. Direct IDE binaries
// and launchers that require their own flags remain explicit workloads.
func IDELink(executable string, args []string) (bool, error) {
	raw, ok := editorLinkURL(executable, args)
	if !ok {
		return false, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || ((u.Scheme != "vscode" || u.Host != "vscode-remote") && (u.Scheme != "jetbrains-gateway" || u.Host != "connect")) {
		return true, fmt.Errorf("invalid editor link")
	}
	if core.HasBinaryOverride(executable) {
		return false, nil
	}
	return browser(raw)
}

// Editor is the native equivalent of open -a NAME [path] on macOS.
func Editor(executable string, args []string) (bool, error) {
	if runtime.GOOS != "darwin" || executable != "open" || core.HasBinaryOverride("open") || len(args) < 2 || len(args) > 3 || args[0] != "-a" {
		return false, nil
	}
	if len(args) == 3 {
		if args[2] == "" {
			return true, fmt.Errorf("invalid editor path")
		}
		path, err := filepath.Abs(args[2])
		if err != nil {
			return true, err
		}
		return openEditor(args[1], path)
	}
	return openEditor(args[1], "")
}

func editorLinkURL(executable string, args []string) (string, bool) {
	var raw string
	switch {
	case (executable == "open" || executable == "xdg-open") && len(args) == 1:
		raw = args[0]
	case executable == "cmd" && len(args) == 4 && args[0] == "/c" && args[1] == "start" && args[2] == "":
		raw = args[3]
	default:
		return "", false
	}
	return raw, true
}
