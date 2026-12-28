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

// A ** component can consume zero or more directories. Retry only the
// latest ** so repeated globstars cannot cause exponential backtracking.
// A trailing /** must consume at least one path component.
func excludesMatch(pattern, name string) bool {
	var retryPattern, retryName string
	for name != "" {
		part, rest, more := strings.Cut(pattern, "/")
		if part == "**" {
			if !more {
				return true
			}
			retryPattern, retryName = rest, name
			pattern = rest
			continue
		}
		component, tail, _ := strings.Cut(name, "/")
		if yes, _ := path.Match(part, component); yes && more == (tail != "") {
			pattern, name = rest, tail
			continue
		}
		_, retryName, _ = strings.Cut(retryName, "/")
		if retryName == "" {
			return false
		}
		pattern, name = retryPattern, retryName
	}
	return pattern == ""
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
	if ignoredPath(name, e.Name(), e.IsDir(), rules, scan.fold) {
		return true
	}
	if e.IsDir() {
		return scan.walk(name+"/", rules)
	}
	scan.files = append(scan.files, strings.TrimPrefix(name, prefix))
	return true
}

func ignoredPath(name, leaf string, directory bool, rules []excludeRule, fold bool) bool {
	if fold {
		leaf, name = strings.ToLower(leaf), strings.ToLower(name)
	}
	// Only the last matching rule determines inclusion.
	for i := len(rules) - 1; i >= 0; i-- {
		r := rules[i]
		if r.directory && !directory {
			continue
		}
		target := leaf
		if r.rooted {
			target = name[len(r.base):]
		}
		if excludesMatch(r.pattern, target) {
			return !r.negate
		}
	}
	return false
}

func parseExcludes(rules []excludeRule, data []byte, base string, fold bool) ([]excludeRule, bool) {
	for _, line := range strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n") {
		line = strings.TrimRight(line, " \r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.ReplaceAll(line, `\ `, " ")
		if len(line) > 4096 || strings.ContainsAny(line, "\\\x00") || strings.Contains(line, "***") {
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
		// Git spells a negated class [!...] as well as [^...].
		// Leave unsupported classes to Git instead of silently missing a rule.
		rule.pattern = strings.ReplaceAll(rule.pattern, "[!", "[^")
		if !validExcludePattern(rule.pattern) {
			return nil, false
		}
		rules = append(rules, rule)
	}
	return rules, true
}

func validExcludePattern(pattern string) bool {
	_, err := path.Match(pattern, "")
	return err == nil && !strings.Contains(pattern, "[[:")
}

func gitMarker(name string, fold bool) bool {
	return name == ".git" || fold && strings.EqualFold(name, ".git")
}
