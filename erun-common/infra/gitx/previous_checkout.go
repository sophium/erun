package gitx

import (
	"bufio"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// PreviousCheckout matches only untracked paths supplied by the working tree
// scan. Git has no history for ignored files, so dates are supporting evidence.
type PreviousCheckout struct {
	From, To, ID string
	at           time.Time
	root, prefix string
	fold         bool
	dirs         map[string]*checkoutDirectory
}

type checkoutDirectory struct {
	tree     *object.Tree
	entries  map[string]object.TreeEntry
	rules    []excludeRule
	excluded bool
}

// ReadPreviousCheckout reads the worktree's own HEAD log, including switches
// made while Desktop was closed. An unavailable history disables grouping.
func ReadPreviousCheckout(dir string) *PreviousCheckout {
	repo, ok := LocalRepository(dir)
	if !ok {
		return nil
	}
	logDir, ok := LocalGitDir(dir)
	if !ok {
		return nil
	}
	f, err := os.Open(filepath.Join(logDir, "logs", "HEAD"))
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	scanner := bufio.NewScanner(f)
	var last string
	for scanner.Scan() {
		if strings.Contains(scanner.Text(), "\tcheckout: moving from ") {
			last = scanner.Text()
		}
	}
	if scanner.Err() != nil || last == "" {
		return nil
	}
	return readCheckoutTree(repo, dir, last)
}

func readCheckoutTree(repo *git.Repository, dir, line string) *PreviousCheckout {
	meta, message, _ := strings.Cut(line, "\tcheckout: moving from ")
	fields := strings.Fields(meta)
	from, to, ok := strings.Cut(message, " to ")
	if !ok || from == "" || to == "" || from == to || len(fields) < 5 || !plumbing.IsHash(fields[0]) {
		return nil
	}
	stamp := fields[len(fields)-2]
	seconds, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || seconds > time.Now().Unix() {
		return nil
	}
	return openCheckout(repo, dir, fields[0], &PreviousCheckout{
		From: from, To: to, ID: fields[0] + ":" + fields[1] + ":" + stamp,
		at: time.Unix(seconds, 0), root: dir, dirs: make(map[string]*checkoutDirectory),
	})
}

func openCheckout(repo *git.Repository, dir, hash string, c *PreviousCheckout) *PreviousCheckout {
	commit, err := repo.CommitObject(plumbing.NewHash(hash))
	if err != nil {
		return nil
	}
	tree, err := commit.Tree()
	if err != nil {
		return nil
	}
	wt, err := repo.Worktree()
	if err != nil {
		return nil
	}
	prefix, ok := relativePrefix(dir, wt.Filesystem.Root())
	if !ok {
		return nil
	}
	setting, ok := localOption(dir, "core", "ignorecase")
	if !ok || (setting != "" && setting != "true" && setting != "false") {
		return nil
	}
	c.prefix, c.fold = prefix, setting == "true"
	c.dirs[""] = c.loadDirectory(tree, "", nil, false)
	return c
}

func (c *PreviousCheckout) loadDirectory(tree *object.Tree, base string, rules []excludeRule, excluded bool) *checkoutDirectory {
	d := &checkoutDirectory{tree: tree, rules: rules, excluded: excluded, entries: make(map[string]object.TreeEntry)}
	if tree == nil {
		return d
	}
	for _, entry := range tree.Entries {
		name := entry.Name
		if c.fold {
			name = strings.ToLower(name)
		}
		d.entries[name] = entry
	}
	if _, found := d.entries[".gitignore"]; !found || excluded {
		return d
	}
	return c.withRules(d, base)
}

func (c *PreviousCheckout) withRules(d *checkoutDirectory, base string) *checkoutDirectory {
	rules := d.rules
	file, err := d.tree.File(".gitignore")
	if err != nil || !file.Mode.IsFile() || file.Mode == filemode.Symlink || file.Size > 1<<20 {
		return nil
	}
	data, err := file.Contents()
	if err != nil {
		return nil
	}
	// Siblings share the parent's immutable rule prefix.
	parsed, ok := parseExcludes(rules[:len(rules):len(rules)], []byte(data), base, c.fold)
	if !ok {
		return nil
	}
	d.rules = parsed
	return d
}

func (c *PreviousCheckout) directory(base string) *checkoutDirectory {
	if d, ok := c.dirs[base]; ok {
		return d
	}
	parent, leaf := path.Split(strings.TrimSuffix(base, "/"))
	p := c.directory(parent)
	if p == nil {
		return nil
	}
	var tree *object.Tree
	if entry, found := p.entries[leaf]; found {
		if entry.Mode != filemode.Dir {
			return nil
		}
		child, err := p.tree.Tree(entry.Name)
		if err != nil {
			return nil
		}
		tree = child
	}
	excluded := p.excluded || ignoredPath(parent+leaf, leaf, true, p.rules, c.fold)
	d := c.loadDirectory(tree, base, p.rules, excluded)
	c.dirs[base] = d
	return d
}

// Matches leaves new edits, same-second timestamps and previously tracked
// files in the normal review, even under an ignored parent.
func (c *PreviousCheckout) Matches(file string) bool {
	if c == nil || !filepath.IsLocal(file) {
		return false
	}
	name := c.prefix + file
	if c.fold {
		if !asciiPath(name) {
			return false
		}
		name = strings.ToLower(name)
	}
	base, leaf := path.Split(name)
	d := c.directory(base)
	if d == nil {
		return false
	}
	if _, tracked := d.entries[leaf]; tracked {
		return false
	}
	if !d.excluded && !ignoredPath(name, leaf, false, d.rules, c.fold) {
		return false
	}
	return olderThanCheckout(filepath.Join(c.root, filepath.FromSlash(file)), c.at)
}

func olderThanCheckout(file string, at time.Time) bool {
	info, err := os.Lstat(file)
	return err == nil && (info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0) && info.ModTime().Before(at)
}
