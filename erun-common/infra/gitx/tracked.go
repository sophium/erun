package gitx

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/go-git/go-git/v5/plumbing/format/index"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/storage/filesystem"
)

// LocalTrackedClean compares HEAD, the index and tracked files only. Do not
// refresh or write the index. Git owns filters, sparse checkouts, submodules,
// and any repository where a byte comparison could give the wrong verdict.
func LocalTrackedClean(dir string) (clean, handled bool) {
	return scanTracked(dir, nil)
}

// With a destination, collect unstaged paths only. A cleanliness check
// can stop at the first difference, including a staged change.
func scanTracked(dir string, changed map[string]struct{}) (clean, handled bool) {
	if os.Getenv("GIT_INDEX_FILE") != "" {
		return false, false
	}
	repo, ok := historyRepository(dir)
	if !ok {
		return false, false
	}
	wt, err := repo.Worktree()
	if err != nil {
		return false, false
	}
	if !simpleAttributes(dir, repo) || !noExternalAttributes() {
		return false, false
	}
	mode, ok := trackedFileMode(dir)
	if !ok {
		return false, false
	}
	tree, idx, ok := headAndIndex(repo)
	if !ok {
		return false, false
	}
	root, err := os.OpenRoot(wt.Filesystem.Root())
	if err != nil {
		return false, false
	}
	defer func() { _ = root.Close() }()
	lfRules, ok := trackedRules(root, idx)
	if !ok {
		return false, false
	}
	return compareTracked(dir, wt.Filesystem.Root(), tree, idx, changed, root, mode, lfRules)
}

func simpleAttributes(dir string, repo *git.Repository) bool {
	storage, ok := repo.Storer.(*filesystem.Storage)
	if !ok {
		return false
	}
	if _, err := storage.Filesystem().Stat("info/attributes"); !os.IsNotExist(err) {
		return false
	}
	sources, ok := localSettings(dir)
	if !ok {
		return false
	}
	for _, src := range sources {
		core := src.Section("core")
		if core.HasOption("attributesfile") || core.HasOption("sparsecheckout") || core.HasOption("worktree") {
			return false
		}
		if v := core.Option("autocrlf"); v != "" && v != "false" {
			return false
		}
	}
	return true
}

func noExternalAttributes() bool {
	xdg := os.Getenv("XDG_CONFIG_HOME")
	if xdg == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return false
		}
		xdg = filepath.Join(home, ".config")
	}
	for _, path := range []string{filepath.Join(xdg, "git", "attributes"), "/etc/gitattributes"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			return false
		}
	}
	return true
}

func headAndIndex(repo *git.Repository) (*object.Tree, *index.Index, bool) {
	head, err := repo.Head()
	if err != nil {
		return nil, nil, false
	}
	commit, err := repo.CommitObject(head.Hash())
	if err != nil {
		return nil, nil, false
	}
	tree, err := commit.Tree()
	if err != nil {
		return nil, nil, false
	}
	idx, err := repo.Storer.Index()
	if err != nil {
		return nil, nil, false
	}
	return tree, idx, true
}

func trackedRules(root *os.Root, idx *index.Index) (map[string]bool, bool) {
	checked := map[string]bool{}
	lfRules := map[string]bool{}
	for _, entry := range idx.Entries {
		if entry.Stage != 0 || entry.SkipWorktree || entry.IntentToAdd || !slices.Contains([]filemode.FileMode{filemode.Regular, filemode.Executable, filemode.Symlink}, entry.Mode) {
			return nil, false
		}
		name := filepath.FromSlash(entry.Name)
		for parent := filepath.Dir(name); !checked[parent]; parent = filepath.Dir(parent) {
			if !readTrackedRules(root, parent, lfRules) {
				return nil, false
			}
			checked[parent] = true
		}
	}
	return lfRules, true
}

func readTrackedRules(root *os.Root, parent string, lfRules map[string]bool) bool {
	attr := filepath.Join(parent, ".gitattributes")
	if info, e := root.Lstat(attr); !os.IsNotExist(e) {
		if e != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return false
		}
		data, e := root.ReadFile(attr)
		if e != nil {
			return false
		}
		return parseTrackedRules(data, parent, lfRules)

	}
	return true
}

func compareTracked(dir, top string, tree *object.Tree, idx *index.Index, changed map[string]struct{}, root *os.Root, mode string, lfRules map[string]bool) (clean, handled bool) {
	if changed == nil {
		dirty := false
		handled = stagedChanges(tree, idx, func(string, byte) bool { dirty = true; return false })
		if dirty {
			return false, true
		}
		if !handled {
			return false, false
		}
	}
	prefix, ok := relativePrefix(dir, top)
	if !ok {
		return false, false
	}
	return unstagedChanges(root, idx, prefix, changed, mode, lfRules)
}

func unstagedChanges(root *os.Root, idx *index.Index, prefix string, changed map[string]struct{}, mode string, lfRules map[string]bool) (bool, bool) {
	for _, entry := range idx.Entries {
		relative, inside := strings.CutPrefix(entry.Name, prefix)
		if changed != nil && !inside {
			continue
		}
		same, ok := trackedFileMatches(root, entry, mode, lfRules)
		if !ok {
			return false, false
		}
		if !same {
			if changed == nil {
				return false, true
			}
			changed[relative] = struct{}{}
		}
	}
	return len(changed) == 0, true
}

func trackedFileMatches(root *os.Root, entry *index.Entry, mode string, lfRules map[string]bool) (bool, bool) {
	name := filepath.FromSlash(entry.Name)
	info, err := root.Lstat(name)
	if os.IsNotExist(err) {
		return false, true
	}
	if entry.Mode == filemode.Symlink {
		target, e := root.Readlink(name)
		if e != nil {
			return false, false
		}
		if plumbing.ComputeHash(plumbing.BlobObject, []byte(target)) != entry.Hash {
			return false, true
		}
		return true, true
	}
	if err != nil || !info.Mode().IsRegular() {
		return false, false
	}
	if mode != "false" && (info.Mode()&0o100 != 0) != (entry.Mode == filemode.Executable) {
		return false, true
	}
	return compareTrackedBlob(root, name, info, entry, lfRules)
}

func compareTrackedBlob(root *os.Root, name string, info os.FileInfo, entry *index.Entry, lfRules map[string]bool) (bool, bool) {
	f, err := root.Open(name)
	if err != nil {
		return false, false
	}
	h := plumbing.NewHasher(plumbing.BlobObject, info.Size())
	n, err := io.Copy(h, f)
	closeErr := f.Close()
	if err != nil || closeErr != nil || n != info.Size() {
		return false, false
	}
	if h.Sum() != entry.Hash {
		// A different byte stream may normalize to the indexed LF text.
		for parent := filepath.Dir(name); ; parent = filepath.Dir(parent) {
			if lfRules[parent] {
				return false, false
			}
			if parent == filepath.Dir(parent) {
				break
			}
		}
		return false, true
	}
	return true, true
}

func parseTrackedRules(data []byte, parent string, lfRules map[string]bool) bool {
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		if len(fields) != 3 || fields[1] != "text" || fields[2] != "eol=lf" {
			return false
		}
		lfRules[parent] = true
	}
	return true
}

func trackedFileMode(dir string) (string, bool) {
	mode, ok := localOption(dir, "core", "filemode")
	if !ok || mode != "" && mode != "true" && mode != "false" {
		return "", false
	}
	return mode, true
}
