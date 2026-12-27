package terminal

import (
	"crypto/rand"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/jetbrainsconfig"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/base/sshknownhosts"
	"github.com/sophium/erun/erun-common/primitive/open/sshconn"
	"github.com/sophium/erun/erun-ui/internal/commandtrace"
)

func useNativeEditor() bool { return core.DesktopPolicyEnabled() && os.Getenv("ERUN_APP_CLI") == "" }

func remoteEditor(result config.OpenResult, ide string, p StartParams) (StartParams, error) {
	commandtrace.Command("erun", p.Args...)
	info := sshconn.SSHConnectionInfoForResult(result)
	commandtrace.Command("ssh-keyscan", "-p", strconv.Itoa(info.Port), info.Host)
	if _, err := sshknownhosts.UpsertDefaultKnownHost(info.HostAlias, info.Host, info.Port); err != nil {
		return StartParams{}, fmt.Errorf("update local known_hosts: %w", err)
	}
	uri := "vscode://vscode-remote/ssh-remote+" + url.PathEscape(info.HostAlias) + (&url.URL{Path: info.WorkspacePath}).EscapedPath()
	if ide == "intellij" {
		link, err := gatewayLink(info)
		if err != nil {
			return StartParams{}, err
		}
		if link == "" {
			p.Executable, p.Args, err = LocalOpenIDECommand(runtime.GOOS, ide, "")
			if err == nil {
				p.Args = p.Args[:len(p.Args)-1]
			}
			return p, err
		}
		uri = link
	}
	p.EditorLink = true
	p.Executable, p.Args = "xdg-open", []string{uri}
	switch runtime.GOOS {
	case "darwin":
		p.Executable = "open"
	case "windows":
		p.Executable, p.Args = "cmd", []string{"/c", "start", "", uri}
	}
	return p, nil
}

func gatewayLink(info model.SSHConnectionInfo) (string, error) {
	dir, err := jetbrainsconfig.ResolveOptionsDir(model.HostOS(runtime.GOOS), os.UserHomeDir, filepath.Glob, os.Stat)
	if err != nil {
		// A first launch has no options directory. Start IDEA to create it.
		return "", nil //nolint:nilerr
	}
	entry := jetbrainsconfig.ProjectEntry{ConfigID: jetbrainsconfig.StableConfigID(info.HostAlias), HostAlias: info.HostAlias, User: info.User, IdentityFile: info.PrivateKeyPath, ProjectPath: info.WorkspacePath, Port: info.Port, ProductCode: "IU", TimestampMilli: time.Now().UnixMilli()}
	if err = jetbrainsconfig.UpsertOptionsFiles(dir, entry); err != nil {
		return "", err
	}
	recent, found, err := jetbrainsconfig.FindRecentProject(dir, entry.ConfigID, entry.ProjectPath)
	if err != nil || !found {
		return "", err
	}
	uri, _ := jetbrainsconfig.GatewayProjectURI(recent, rand.Text)
	return uri, nil
}
