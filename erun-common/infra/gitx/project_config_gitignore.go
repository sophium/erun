package gitx

import (
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/format/index"

	"github.com/go-git/go-git/v5/storage/filesystem"
	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/core"
)

// ProjectConfigGitIgnoreFix is the remedy: git cannot negate a file inside a bare
// ignored directory, so the directory pattern must become a glob.
const ProjectConfigGitIgnoreFix = `replace a bare ".erun/" ignore with ".erun/*" plus "!.erun/config.yaml"`

// ProjectConfigGitIgnored reports whether .erun/config.yaml exists and git ignores
// it; detection failures report present=false silently.
func ProjectConfigGitIgnored(ctx core.Context, projectRoot string) (present, ignored bool, err error) {
	if !projectConfigFileExists(projectRoot) {
		return false, false, nil
	}

	relPath := filepath.Join(config.ProjectConfigDir, config.ConfigFile)
	ctx.TraceCommand(projectRoot, "git", "check-ignore", "-q", "--", relPath)
	if ignored, ok := localConfigIgnored(projectRoot, filepath.ToSlash(relPath)); ok {
		return true, ignored, nil
	}
	cmd := core.Command("git", "-C", projectRoot, "check-ignore", "-q", "--", relPath)
	runErr := cmd.Run()
	if runErr == nil {
		return true, true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) && exitErr.ExitCode() == 1 {
		return true, false, nil
	}
	return true, false, runErr
}

func projectConfigFileExists(projectRoot string) bool {
	configFilePath, err := config.ProjectConfigPath(projectRoot)
	if err != nil {
		return false
	}
	_, err = os.Stat(configFilePath)
	return err == nil
}

// WarnIfProjectConfigGitIgnored traces a warning when the project config is gitignored.
func WarnIfProjectConfigGitIgnored(ctx core.Context, projectRoot string) {
	if strings.TrimSpace(projectRoot) == "" {
		return
	}
	_, ignored, err := ProjectConfigGitIgnored(ctx, projectRoot)
	if err != nil || !ignored {
		return
	}
	ctx.Trace("config: .erun/config.yaml is excluded by .gitignore -- this resolves only on this machine; " + ProjectConfigGitIgnoreFix)
}

// localConfigIgnored checks only the two components of .erun/config.yaml.
// Git stops walking an excluded parent before considering file negations.
// Leave custom index formats, nested worktrees and complex patterns to Git.
func localConfigIgnored(root, rel string) (bool, bool) {
	if os.Getenv("GIT_INDEX_FILE") != "" {
		return false, false
	}
	repo, ok := LocalRepository(root)
	if !ok {
		return false, false
	}
	wt, err := repo.Worktree()
	if err != nil {
		return false, false
	}
	a, err := os.Stat(root)
	b, e := os.Stat(wt.Filesystem.Root())
	if err != nil || e != nil || !os.SameFile(a, b) {
		return false, false
	}
	return configIndex(repo, root, rel)
}

// Only two path components are possible. A leading or middle **/ can
// consume zero directories. A trailing /** requires a descendant.
func configPatternMatches(pattern, target string) bool {
	if strings.Contains(pattern, "**/") {
		if configGlobStar(pattern, target) {
			return true
		}
	}
	yes, _ := path.Match(pattern, target)
	return yes
}

func globalIgnoreFile(root string) (string, bool) {
	global, ok := localOption(root, "core", "excludesfile")
	if !ok {
		return "", false
	}
	if global == "" {
		base := os.Getenv("XDG_CONFIG_HOME")
		if base == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", false
			}
			base = filepath.Join(home, ".config")
		}
		global = filepath.Join(base, "git", "ignore")
	}
	if strings.HasPrefix(global, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", false
		}
		global = filepath.Join(home, global[2:])
	}
	if !filepath.IsAbs(global) {
		return "", false
	}
	return global, true
}

func configGlobStar(pattern, target string) bool {
	// Zero or one consumed directory suffices for this fixed-depth path.
	parts := strings.Split(pattern, "/")
	var literal []string
	for i, v := range parts {
		if v == "**" && i < len(parts)-1 {
			continue
		}
		literal = append(literal, v)
	}
	if yes, _ := path.Match(strings.Join(literal, "/"), target); yes {
		return true
	}
	if parts[0] == "**" && len(literal) == 1 {
		_, name, hasDir := strings.Cut(target, "/")
		if hasDir {
			yes, _ := path.Match(literal[0], name)
			return yes
		}
	}
	return false
}

func configExcludes(repo *git.Repository, root, dir, file, rel string, fold bool) (bool, bool) {
	global, ok := globalIgnoreFile(root)
	if !ok {
		return false, false
	}
	storage, ok := repo.Storer.(*filesystem.Storage)
	if !ok {
		return false, false
	}
	if _, err := storage.Filesystem().Stat("commondir"); err == nil {
		return false, false
	}
	return matchConfigSources(root, dir, file, rel, global, storage, fold)
}

func checkConfigCase(repo *git.Repository, root, dir, file, rel string, idx *index.Index) (bool, bool) {
	caseValue, ok := localOption(root, "core", "ignorecase")
	if !ok {
		return false, false
	}
	fold := strings.EqualFold(caseValue, "true") || caseValue == "1"
	if !fold && caseValue != "" && caseValue != "0" && !strings.EqualFold(caseValue, "false") {
		return false, false
	}
	if fold {
		for _, e := range idx.Entries {
			if strings.EqualFold(e.Name, rel) {
				return false, false
			}
		}
	}
	return configExcludes(repo, root, dir, file, rel, fold)
}

func configIndex(repo *git.Repository, root, rel string) (bool, bool) {
	dir, file, ok := strings.Cut(rel, "/")
	if !ok || strings.Contains(file, "/") {
		return false, false
	}
	if info, err := os.Lstat(filepath.Join(root, dir)); err != nil || !info.IsDir() {
		return false, false
	}
	idx, err := repo.Storer.Index()
	if err != nil {
		return false, false
	}
	if _, err := idx.Entry(rel); err == nil {
		return false, true
	}
	if _, err := idx.Entry(dir); err == nil {
		return false, false
	}
	return checkConfigCase(repo, root, dir, file, rel, idx)
}

func matchConfigSources(root, dir, file, rel, global string, storage *filesystem.Storage, fold bool) (bool, bool) {
	var parent, ignored bool
	for i, source := range []string{global, filepath.Join(storage.Filesystem().Root(), "info", "exclude"), filepath.Join(root, ".gitignore"), filepath.Join(root, dir, ".gitignore")} {
		if i == 3 && parent {
			return true, true
		}
		rules, ok := readExcludes(nil, source, "", fold)
		if !ok {
			return false, false
		}
		parent, ignored = applyConfigRules(rules, dir, file, rel, i, parent, ignored)

	}
	return ignored, true
}

func applyConfigRules(rules []excludeRule, dir, file, rel string, i int, parent, ignored bool) (bool, bool) {
	for _, r := range rules {
		if i != 3 && configPatternMatches(r.pattern, dir) {
			parent = !r.negate
		}
		target := file
		if r.rooted && i != 3 {
			target = rel
		}
		if !r.directory && configPatternMatches(r.pattern, target) {
			ignored = !r.negate
		}
	}
	return parent, ignored
}
