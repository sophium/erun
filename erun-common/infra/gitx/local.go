package gitx

import (
	"errors"
	"os"
	"strings"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/storage/filesystem"
	"github.com/sophium/erun/erun-common/base/core"
)

// LocalRepository opens ordinary checkouts, including linked worktrees.
// Git owns custom object stores, explicit overrides and unsupported formats.
func LocalRepository(dir string) (*git.Repository, bool) {
	if core.HasBinaryOverride("git") {
		return nil, false
	}
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE"} {
		if os.Getenv(key) != "" {
			return nil, false
		}
	}
	repo, err := git.PlainOpenWithOptions(dir, &git.PlainOpenOptions{DetectDotGit: true, EnableDotGitCommonDir: true})
	if err != nil {
		return nil, false
	}
	cfg, err := repo.Config()
	if err != nil || cfg.Core.IsBare || cfg.Raw.Section("extensions").Option("refstorage") != "" || cfg.Raw.Section("extensions").Option("objectformat") == "sha256" {
		return nil, false
	}
	return repo, true
}

func LocalGitDir(dir string) (string, bool) {
	repo, ok := LocalRepository(dir)
	if !ok {
		return "", false
	}
	storage, ok := repo.Storer.(*filesystem.Storage)
	if !ok {
		return "", false
	}
	return storage.Filesystem().Root(), true
}

// LocalRevision handles erun's local commit, tree and tag lookups. A false
// handled flag leaves other revision syntax to Git's own revision parser.
func LocalRevision(dir, ref string) (value string, found, handled bool) {
	repo, ok := LocalRepository(dir)
	if !ok {
		return "", false, false
	}
	if strings.HasPrefix(ref, "refs/") && !strings.ContainsAny(ref, "^~:") {
		r, err := repo.Reference(plumbing.ReferenceName(ref), true)
		if errors.Is(err, plumbing.ErrReferenceNotFound) {
			return "", false, true
		}
		if err != nil {
			return "", false, false
		}
		return r.Hash().String(), true, true
	}
	plain := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(ref, "^{tree}"), "^{commit}"), "^{}")
	if plain != "HEAD" && plain == ref && !strings.ContainsAny(ref, "~^") && !plumbing.IsHash(ref) {
		return "", false, false
	}
	hash, err := repo.ResolveRevision(plumbing.Revision(plain))
	if err != nil {
		return "", false, false
	}
	if strings.HasSuffix(ref, "^{tree}") {
		commit, err := repo.CommitObject(*hash)
		if err != nil {
			return "", false, false
		}
		return commit.TreeHash.String(), true, true
	}
	return hash.String(), true, true
}

func LocalMergeBase(dir, a, b string) (string, bool) {
	repo, ok := LocalRepository(dir)
	if !ok {
		return "", false
	}
	x, err := repo.ResolveRevision(plumbing.Revision(a))
	if err != nil {
		return "", false
	}
	y, err := repo.ResolveRevision(plumbing.Revision(b))
	if err != nil {
		return "", false
	}
	left, err := repo.CommitObject(*x)
	if err != nil {
		return "", false
	}
	right, err := repo.CommitObject(*y)
	if err != nil {
		return "", false
	}
	bases, err := left.MergeBase(right)
	if err != nil || len(bases) != 1 {
		return "", false
	}
	return bases[0].Hash.String(), true
}
