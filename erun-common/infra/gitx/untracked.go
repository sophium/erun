package gitx

import (
	"os"
	"path"
	"path/filepath"
	"strings"

	git "github.com/go-git/go-git/v5"

	"github.com/go-git/go-git/v5/storage/filesystem"
)

// Keep ignore precedence from global excludes through each nested
// .gitignore. An excluded directory cuts off all descendant negations.
type excludeRule struct {
	base, pattern             string
	directory, rooted, negate bool
}

func readExcludes(rules []excludeRule, source, base string, fold bool) ([]excludeRule, bool) {
	info, err := os.Lstat(source)
	if os.IsNotExist(err) {
		return rules, true
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, false
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return nil, false
	}
	return parseExcludes(rules, data, base, fold)
}

// Git's ** between slashes matches zero or more whole directories.
func excludesMatch(pattern, name string) bool {
	if strings.HasPrefix(pattern, "**/") {
		rest := pattern[3:]
		for {
			if yes, _ := path.Match(rest, name); yes {
				return true
			}
			_, tail, more := strings.Cut(name, "/")
			if !more {
				return false
			}
			name = tail
		}
	}
	if before, after, ok := strings.Cut(pattern, "/**/"); ok {
		n := strings.Count(before, "/") + 1
		parts := strings.SplitN(name, "/", n+1)
		if len(parts) <= n {
			return false
		}
		yes, _ := path.Match(before, strings.Join(parts[:n], "/"))
		return yes && excludesMatch("**/"+after, parts[n])
	}
	if strings.HasSuffix(pattern, "/**") {
		before := strings.TrimSuffix(pattern, "/**")
		n := strings.Count(before, "/") + 1
		parts := strings.SplitN(name, "/", n+1)
		if len(parts) <= n {
			return false
		}
		yes, _ := path.Match(before, strings.Join(parts[:n], "/"))
		return yes
	}
	yes, _ := path.Match(pattern, name)
	return yes
}

func asciiPath(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 128 {
			return false
		}
	}
	return true
}

func localUntracked(dir string) ([]string, bool) {
	if os.Getenv("GIT_INDEX_FILE") != "" {
		return nil, false
	}
	repo, ok := LocalRepository(dir)
	if !ok {
		return nil, false
	}
	storage, ok := repo.Storer.(*filesystem.Storage)
	if !ok {
		return nil, false
	}
	if _, err := storage.Filesystem().Stat("commondir"); !os.IsNotExist(err) {
		return nil, false
	}
	wt, err := repo.Worktree()
	if err != nil {
		return nil, false
	}
	top := wt.Filesystem.Root()
	prefix, ok := relativePrefix(dir, top)
	if !ok {
		return nil, false
	}
	return scanUntracked(dir, top, prefix, storage, repo)
}

func scanUntracked(dir, top, prefix string, storage *filesystem.Storage, repo *git.Repository) ([]string, bool) {
	setting, ok := localOption(dir, "core", "ignorecase")
	if !ok || setting != "" && setting != "true" && setting != "false" {
		return nil, false
	}
	fold := setting == "true"
	global, ok := globalIgnoreFile(dir)
	if !ok {
		return nil, false
	}
	var rules []excludeRule
	for _, file := range []string{global, filepath.Join(storage.Filesystem().Root(), "info", "exclude")} {
		rules, ok = readExcludes(rules, file, "", fold)
		if !ok {
			return nil, false
		}
	}
	tracked, ok := trackedNames(repo, fold)
	if !ok {
		return nil, false
	}
	scan := untrackedScan{top: top, prefix: prefix, fold: fold, tracked: tracked}
	if !scan.walk("", rules) {
		return nil, false
	}
	return scan.files, true
}

func trackedNames(repo *git.Repository, fold bool) (map[string]bool, bool) {
	idx, err := repo.Storer.Index()
	if err != nil {
		return nil, false
	}
	tracked := make(map[string]bool, len(idx.Entries))
	for _, e := range idx.Entries {
		if e.SkipWorktree || e.Stage != 0 {
			return nil, false
		}
		if fold && !asciiPath(e.Name) {
			return nil, false
		}
		tracked[e.Name] = true
	}
	return tracked, true
}

type untrackedScan struct {
	top, prefix string
	fold        bool
	tracked     map[string]bool
	files       []string
}

func (scan *untrackedScan) walk(base string, rules []excludeRule) bool {
	top, fold := scan.top, scan.fold
	parent := filepath.Join(top, filepath.FromSlash(base))
	rules, ok := readExcludes(rules, filepath.Join(parent, ".gitignore"), base, fold)
	if !ok {
		return false
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if fold && !asciiPath(e.Name()) {
			return false
		}
		if gitMarker(e.Name(), fold) {
			if base != "" {
				return false
			}
			continue
		}
		if !scan.visit(base+e.Name(), e, rules) {
			return false
		}
	}
	return true
}

func (scan *untrackedScan) visit(name string, e os.DirEntry, rules []excludeRule) bool {
	prefix, tracked := scan.prefix, scan.tracked
	if !strings.HasPrefix(name, prefix) && !strings.HasPrefix(prefix, name+"/") {
		return true
	}
	if tracked[name] {
		return !e.IsDir()
	}
	if ignoredEntry(name, e, rules, scan.fold) {
		return true
	}
	if e.IsDir() {
		return scan.walk(name+"/", rules)
	}
	scan.files = append(scan.files, strings.TrimPrefix(name, prefix))
	return true
}

func ignoredEntry(name string, e os.DirEntry, rules []excludeRule, fold bool) bool {
	ignored := false
	for _, r := range rules {
		if r.directory && !e.IsDir() {
			continue
		}
		target := e.Name()
		if r.rooted {
			target = strings.TrimPrefix(name, r.base)
		}
		if fold {
			target = strings.ToLower(target)
		}
		if excludesMatch(r.pattern, target) {
			ignored = !r.negate
		}
	}
	return ignored
}

func parseExcludes(rules []excludeRule, data []byte, base string, fold bool) ([]excludeRule, bool) {
	for _, line := range strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n") {
		line = strings.TrimRight(line, " \r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if len(line) > 4096 || strings.ContainsAny(line, "\\[\x00?") || strings.Contains(line, "***") {
			return nil, false
		}
		if fold {
			if !asciiPath(line) {
				return nil, false
			}
			line = strings.ToLower(line)
		}
		rule := excludeRule{base: base, negate: strings.HasPrefix(line, "!"), directory: strings.HasSuffix(line, "/")}
		line = strings.TrimSuffix(strings.TrimPrefix(line, "!"), "/")
		rule.rooted = strings.Contains(line, "/")
		rule.pattern = strings.TrimPrefix(line, "/")
		if strings.Count(rule.pattern, "**") > 1 {
			return nil, false
		}
		rules = append(rules, rule)
	}
	return rules, true
}

func gitMarker(name string, fold bool) bool {
	return name == ".git" || fold && strings.EqualFold(name, ".git")
}
