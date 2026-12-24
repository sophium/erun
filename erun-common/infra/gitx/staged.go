package gitx

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// localStagedFiles implements diff --cached --relative --name-only -z.
// If additions and deletions coexist, Git may report a rename, including
// across the requested directory boundary. Leave that decision to Git.
func localStagedFiles(dir string) ([]string, bool) {
	if os.Getenv("GIT_INDEX_FILE") != "" {
		return nil, false
	}
	repo, ok := historyRepository(dir)
	if !ok {
		return nil, false
	}
	if !simpleStaging(dir) {
		return nil, false
	}
	wt, err := repo.Worktree()
	if err != nil {
		return nil, false
	}
	prefix, ok := relativePrefix(dir, wt.Filesystem.Root())
	if !ok {
		return nil, false
	}
	tree, idx, ok := headAndIndex(repo)
	if !ok {
		return nil, false
	}
	return stagedPaths(tree, idx, prefix)
}

func simpleStaging(dir string) bool {
	cfgs, ok := localSettings(dir)
	if !ok {
		return false
	}
	for _, cfg := range cfgs {
		if cfg.Section("diff").HasOption("orderFile") || cfg.Section("core").HasOption("worktree") || cfg.Section("core").HasOption("sparsecheckout") {
			return false
		}
	}
	return true
}

func stagedPaths(tree *object.Tree, idx *index.Index, prefix string) ([]string, bool) {
	for _, e := range idx.Entries {
		if e.Stage != 0 || e.IntentToAdd || e.SkipWorktree || e.Mode == filemode.Submodule {
			return nil, false
		}
	}
	return changedPaths(tree, idx, prefix)
}

// The index and a recursive Git tree walk both sort on full path bytes.
func stagedChanges(tree *object.Tree, idx *index.Index, visit func(string, byte) bool) bool {
	walk := object.NewTreeWalker(tree, true, nil)
	defer walk.Close()
	i := 0
	for {
		name, entry, err := walk.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || entry.Mode == filemode.Submodule {
			return false
		}
		if entry.Mode == filemode.Dir {
			continue
		}
		var ok bool
		i, ok = visitStagedEntry(idx, i, name, entry, visit)
		if !ok {
			return false
		}
	}
	for ; i < len(idx.Entries); i++ {
		if !visit(idx.Entries[i].Name, 'A') {
			return false
		}
	}
	return true
}

func relativePrefix(dir, root string) (string, bool) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", false
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return "", false
	}
	top, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(top, abs)
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	prefix := ""
	if rel != "." {
		prefix = filepath.ToSlash(rel) + "/"
	}
	return prefix, true
}

func changedPaths(tree *object.Tree, idx *index.Index, prefix string) ([]string, bool) {
	var paths []string
	var added, deleted bool
	ok := stagedChanges(tree, idx, func(name string, change byte) bool {
		added = added || change == 'A'
		deleted = deleted || change == 'D'
		if added && deleted {
			return false
		}
		if path, inside := strings.CutPrefix(name, prefix); inside {
			paths = append(paths, path)
		}
		return true
	})
	if !ok {
		return nil, false
	}
	return paths, true
}

func visitStagedEntry(idx *index.Index, i int, name string, entry object.TreeEntry, visit func(string, byte) bool) (int, bool) {
	for i < len(idx.Entries) && idx.Entries[i].Name < name {
		if !visit(idx.Entries[i].Name, 'A') {
			return i, false
		}
		i++
	}
	if i == len(idx.Entries) || idx.Entries[i].Name != name {
		if !visit(name, 'D') {
			return i, false
		}
		return i, true
	}
	if idx.Entries[i].Hash != entry.Hash || idx.Entries[i].Mode != entry.Mode {
		if !visit(name, 'M') {
			return i, false
		}
	}
	i++
	return i, true
}
