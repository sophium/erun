package registry

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sophium/erun/erun-common/base/core"
	"gopkg.in/yaml.v3"
)

// GitHubToken resolves github.com credentials without executing gh. Handled
// with an empty token means there is no configured account. An explicit
// wrapper, unreadable config or keyring-backed account needs the provider.
func GitHubToken(owner string) (token string, handled bool) {
	if core.HasBinaryOverride("gh") {
		return "", false
	}
	owner = strings.TrimSpace(owner)
	if owner == "" {
		if t, ok := GhcrTokenFromEnv(); ok {
			return t, true
		}
	}
	dir, ok := githubConfigDir()
	if !ok {
		return "", false
	}
	data, err := os.ReadFile(filepath.Join(dir, "hosts.yml"))
	if err != nil {
		return "", errors.Is(err, os.ErrNotExist)
	}
	return githubAccountToken(data, owner)
}

func githubAccountToken(data []byte, owner string) (token string, handled bool) {
	var hosts map[string]struct {
		User  string
		Token string `yaml:"oauth_token"`
		Users map[string]struct {
			Token string `yaml:"oauth_token"`
		}
	}
	if yaml.Unmarshal(data, &hosts) != nil {
		return "", false
	}
	h, ok := hosts["github.com"]
	if !ok {
		return "", true
	}
	if owner == "" {
		owner = h.User
	}
	for name, account := range h.Users {
		if strings.EqualFold(name, owner) {
			if t := strings.TrimSpace(account.Token); t != "" {
				return t, true
			}
			if !strings.EqualFold(owner, h.User) {
				return "", false
			}
			break
		}
	}
	if !strings.EqualFold(owner, h.User) {
		return "", true
	}
	token = strings.TrimSpace(h.Token)
	return token, token != ""
}

func githubConfigDir() (string, bool) {
	dir := os.Getenv("GH_CONFIG_DIR")
	if dir == "" {
		switch {
		case os.Getenv("XDG_CONFIG_HOME") != "":
			dir = filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "gh")
		case runtime.GOOS == "windows" && os.Getenv("APPDATA") != "":
			dir = filepath.Join(os.Getenv("APPDATA"), "GitHub CLI")
		default:
			home, err := os.UserHomeDir()
			if err != nil {
				return "", false
			}
			dir = filepath.Join(home, ".config", "gh")
		}
	}
	return dir, true
}
