package gitx

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	gitconfig "github.com/go-git/go-git/v5/config"
	format "github.com/go-git/go-git/v5/plumbing/format/config"
)

// Read ordinary Git configuration in increasing priority order. Leave
// conditional includes, command-line injection and platform-specific scopes
// to Git, since guessing the result can change author or remote identity.
func localSettings(dir string) ([]*format.Config, bool) {
	if os.Getenv("GIT_CONFIG_COUNT") != "" || os.Getenv("GIT_CONFIG_PARAMETERS") != "" || os.Getenv("GIT_CONFIG") != "" {
		return nil, false
	}
	repo, ok := LocalRepository(dir)
	if !ok {
		return nil, false
	}
	local, err := repo.Config()
	if err != nil {
		return nil, false
	}
	paths, ok := userConfigPaths()
	if !ok {
		return nil, false
	}

	paths, ok = worktreeConfigPaths(dir, paths, local)
	if !ok {
		return nil, false
	}
	return readConfigPaths(paths, local)
}

func localOption(dir, section, key string) (string, bool) {
	sources, ok := localSettings(dir)
	if !ok {
		return "", false
	}
	for i := len(sources) - 1; i >= 0; i-- {
		s := sources[i].Section(section)
		if s.HasOption(key) {
			return strings.TrimSpace(s.Option(key)), true
		}
	}
	return "", true
}

// LocalOrigin follows git remote get-url's longest insteadOf match. Only a
// single fetch URL is eligible, so push URLs cannot change the seed target.
func LocalOrigin(dir string) (string, bool) {
	sources, ok := localSettings(dir)
	if !ok {
		return "", false
	}
	var urls []string
	for _, src := range sources {
		urls = append(urls, src.Section("remote").Subsection("origin").OptionAll("url")...)
	}
	if len(urls) != 1 {
		return "", false
	}
	raw := urls[0]
	best, out := 0, raw
	for _, src := range sources {
		for _, rule := range src.Section("url").Subsections {
			for _, prefix := range rule.OptionAll("insteadOf") {
				if len(prefix) > best && strings.HasPrefix(raw, prefix) {
					best, out = len(prefix), rule.Name+strings.TrimPrefix(raw, prefix)
				}
			}
		}
	}
	return out, true
}

func userConfigPaths() ([]string, bool) {
	var paths []string
	if os.Getenv("GIT_CONFIG_NOSYSTEM") != "1" {
		system := os.Getenv("GIT_CONFIG_SYSTEM")
		if system == "" {
			if runtime.GOOS == "windows" {
				return nil, false
			}
			system = "/etc/gitconfig"
		}
		paths = append(paths, system)
	}
	if global := os.Getenv("GIT_CONFIG_GLOBAL"); global != "" {
		paths = append(paths, global)
	} else {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, false
		}
		xdg := os.Getenv("XDG_CONFIG_HOME")
		if xdg == "" {
			xdg = filepath.Join(home, ".config")
		}
		paths = append(paths, filepath.Join(xdg, "git", "config"), filepath.Join(home, ".gitconfig"))
	}
	return paths, true
}

func worktreeConfigPaths(dir string, paths []string, local *gitconfig.Config) ([]string, bool) {
	// An empty slot represents the already parsed repository config.
	paths = append(paths, "")
	ext := local.Raw.Section("extensions")
	if ext.HasOption("worktreeConfig") {
		switch strings.ToLower(ext.Option("worktreeConfig")) {
		case "true", "1", "on", "yes":
			gitDir, ok := LocalGitDir(dir)
			if !ok {
				return nil, false
			}
			paths = append(paths, filepath.Join(gitDir, "config.worktree"))
		case "false", "0", "off", "no":
		default:
			return nil, false
		}
	}
	return paths, true
}

func readConfigPaths(paths []string, local *gitconfig.Config) ([]*format.Config, bool) {
	var sources []*format.Config
	for _, path := range paths {
		if path == "" {
			sources = append(sources, local.Raw)
			continue
		}
		if !filepath.IsAbs(path) {
			return nil, false
		}
		f, err := os.Open(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, false
		}
		cfg, err := gitconfig.ReadConfig(f)
		_ = f.Close()
		if err != nil {
			return nil, false
		}
		sources = append(sources, cfg.Raw)
	}
	for _, src := range sources {
		if src.HasSection("include") || src.HasSection("includeIf") {
			return nil, false
		}
	}
	return sources, true
}
