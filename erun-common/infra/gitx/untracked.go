package gitx

import (
	"os"
	"path"
	"path/filepath"
	"strings"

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
	var files []string
	var walk func(string, []excludeRule) bool
	walk = func(base string, rules []excludeRule) bool {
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
			if e.Name() == ".git" || fold && strings.EqualFold(e.Name(), ".git") {
				if base != "" {
					return false
				}
				continue
			}
			name := base + e.Name()
			if !strings.HasPrefix(name, prefix) && !strings.HasPrefix(prefix, name+"/") {
				continue
			}
			if tracked[name] {
				if e.IsDir() {
					return false
				}
				continue
			}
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
			if ignored {
				continue
			}
			if e.IsDir() {
				if !walk(name+"/", rules) {
					return false
				}
				continue
			}
			files = append(files, strings.TrimPrefix(name, prefix))
		}
		return true
	}
	if !walk("", rules) {
		return nil, false
	}
	return files, true
}
