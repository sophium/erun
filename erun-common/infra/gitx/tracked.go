package gitx

import (
	"io"
	"os"
	"path/filepath"
	"strings"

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
	storage, ok := repo.Storer.(*filesystem.Storage)
	if !ok {
		return false, false
	}
	if _, err := storage.Filesystem().Stat("info/attributes"); !os.IsNotExist(err) {
		return false, false
	}
	sources, ok := localSettings(dir)
	if !ok {
		return false, false
	}
	for _, src := range sources {
		core := src.Section("core")
		if core.HasOption("attributesfile") || core.HasOption("sparsecheckout") || core.HasOption("worktree") {
			return false, false
		}
		if v := core.Option("autocrlf"); v != "" && v != "false" {
			return false, false
		}
	}
	xdg := os.Getenv("XDG_CONFIG_HOME")
	if xdg == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return false, false
		}
		xdg = filepath.Join(home, ".config")
	}
	for _, path := range []string{filepath.Join(xdg, "git", "attributes"), "/etc/gitattributes"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			return false, false
		}
	}
	mode, ok := localOption(dir, "core", "filemode")
	if !ok || mode != "" && mode != "true" && mode != "false" {
		return false, false
	}
	head, err := repo.Head()
	if err != nil {
		return false, false
	}
	commit, err := repo.CommitObject(head.Hash())
	if err != nil {
		return false, false
	}
	tree, err := commit.Tree()
	if err != nil {
		return false, false
	}
	idx, err := repo.Storer.Index()
	if err != nil {
		return false, false
	}
	root, err := os.OpenRoot(wt.Filesystem.Root())
	if err != nil {
		return false, false
	}
	defer root.Close()
	checked := map[string]bool{}
	lfRules := map[string]bool{}
	for _, entry := range idx.Entries {
		if entry.Stage != 0 || entry.SkipWorktree || entry.IntentToAdd || entry.Mode != filemode.Regular && entry.Mode != filemode.Executable && entry.Mode != filemode.Symlink {
			return false, false
		}
		name := filepath.FromSlash(entry.Name)
		for parent := filepath.Dir(name); !checked[parent]; parent = filepath.Dir(parent) {
			attr := filepath.Join(parent, ".gitattributes")
			if info, e := root.Lstat(attr); !os.IsNotExist(e) {
				if e != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
					return false, false
				}
				data, e := root.ReadFile(attr)
				if e != nil {
					return false, false
				}
				for _, line := range strings.Split(string(data), "\n") {
					fields := strings.Fields(line)
					if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
						continue
					}
					if len(fields) != 3 || fields[1] != "text" || fields[2] != "eol=lf" {
						return false, false
					}
					lfRules[parent] = true
				}
			}
			checked[parent] = true
		}
	}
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
	prefix, ok := relativePrefix(dir, wt.Filesystem.Root())
	if !ok {
		return false, false
	}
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
	if mode != "false" && (info.Mode()&0100 != 0) != (entry.Mode == filemode.Executable) {
		return false, true
	}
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
