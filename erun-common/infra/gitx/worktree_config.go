package gitx

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/go-git/go-billy/v5/osfs"
	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/storage/filesystem"
	"github.com/go-git/go-git/v5/storage/filesystem/dotgit"
)

// go-git v5 rejects extensions.worktreeConfig even in format 0. Only
// omit this option during format validation. The original storage and
// config remain intact and localSettings applies the per-worktree layer.
type worktreeValidation struct{ *filesystem.Storage }

func (s worktreeValidation) Config() (*config.Config, error) {
	c, err := s.Storage.Config()
	if err != nil {
		return nil, err
	}
	ext := c.Raw.Section("extensions")
	if !ext.HasOption("worktreeConfig") {
		return nil, git.ErrUnknownExtension
	}
	ext.RemoveOption("worktreeConfig")
	return c, nil
}

func openWorktreeConfig(dir string) (*git.Repository, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	for {
		meta := filepath.Join(root, ".git")
		info, err := os.Lstat(meta)
		if os.IsNotExist(err) && filepath.Dir(root) != root {
			root = filepath.Dir(root)
			continue
		}
		if err != nil {
			return nil, err
		}
		return openWorktreeMetadata(root, meta, info)

	}
}

func openWorktreeMetadata(root, meta string, info os.FileInfo) (*git.Repository, error) {
	if info.Mode().IsRegular() {
		data, err := os.ReadFile(meta)
		if err != nil {
			return nil, err
		}
		target, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
		if !ok || target == "" {
			return nil, git.ErrRepositoryNotExists
		}
		meta = target
		if !filepath.IsAbs(meta) {
			meta = filepath.Join(root, meta)
		}
	} else if !info.IsDir() {
		return nil, git.ErrRepositoryNotExists
	}
	return openWorktreeStorage(root, meta)
}

func openWorktreeStorage(root, meta string) (*git.Repository, error) {
	dot := osfs.New(meta)
	data, err := os.ReadFile(filepath.Join(meta, "commondir"))
	if err == nil {
		common := strings.TrimSpace(string(data))
		if common == "" {
			return nil, git.ErrRepositoryNotExists
		}
		if !filepath.IsAbs(common) {
			common = filepath.Join(meta, common)
		}
		dot = dotgit.NewRepositoryFilesystem(dot, osfs.New(common))
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	store := filesystem.NewStorage(dot, cache.NewObjectLRUDefault())
	repo, err := git.Open(worktreeValidation{store}, osfs.New(root))
	if err != nil {
		return nil, err
	}
	repo.Storer = store
	return repo, nil
}
