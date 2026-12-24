package gitx

import (
	"errors"
	"io"
	"os"
	"strings"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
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
	return openLocalRepository(dir)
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
	return resolveLocalRevision(repo, ref)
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

// LocalAhead counts commits reachable from tip but not base. Never treat a
// failed or incomplete traversal as evidence that a clone is safe to remove.
func LocalAhead(dir, base, tip string) (int, bool) {
	repo, ok := historyRepository(dir)
	if !ok {
		return 0, false
	}
	left, right := localCommit(repo, base), localCommit(repo, tip)
	if left == nil || right == nil {
		return 0, false
	}
	if left.Hash == right.Hash {
		return 0, true
	}
	excluded := map[plumbing.Hash]bool{}
	err := object.NewCommitPreorderIter(left, nil, nil).ForEach(func(c *object.Commit) error { excluded[c.Hash] = true; return nil })
	if err != nil {
		return 0, false
	}
	if excluded[right.Hash] {
		return 0, true
	}
	count := 0
	err = object.NewCommitPreorderIter(right, excluded, nil).ForEach(func(*object.Commit) error { count++; return nil })
	return count, err == nil
}

func localCommit(repo *git.Repository, name string) *object.Commit {
	if name == "FETCH_HEAD" {
		return fetchedCommit(repo)
	}
	if plumbing.IsHash(name) {
		c, _ := repo.CommitObject(plumbing.NewHash(name))
		return c
	}
	if name == "HEAD" {
		head, err := repo.Head()
		if err != nil {
			return nil
		}
		commit, _ := repo.CommitObject(head.Hash())
		return commit
	}
	return namedCommit(repo, name)
}

func historyRepository(dir string) (*git.Repository, bool) {
	repo, ok := LocalRepository(dir)
	if !ok {
		return nil, false
	}
	if shallow, err := repo.Storer.Shallow(); err != nil || len(shallow) > 0 {
		return nil, false
	}
	storage, ok := repo.Storer.(*filesystem.Storage)
	if !ok {
		return nil, false
	}
	if _, err := storage.Filesystem().Stat("info/grafts"); !os.IsNotExist(err) {
		return nil, false
	}
	return checkReplacementRefs(repo)
}

func checkReplacementRefs(repo *git.Repository) (*git.Repository, bool) {
	refs, err := repo.References()
	if err != nil {
		return nil, false
	}
	defer refs.Close()
	for {
		ref, err := refs.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || strings.HasPrefix(ref.Name().String(), "refs/replace/") {
			return nil, false
		}
	}
	return repo, true
}

func namedCommit(repo *git.Repository, name string) *object.Commit {
	var found *object.Commit
	for _, prefix := range []string{"refs/heads/", "refs/remotes/", "refs/tags/", "refs/"} {
		refName := plumbing.ReferenceName(prefix + name)
		if refName.Validate() != nil {
			continue
		}
		ref, err := repo.Reference(refName, true)
		if errors.Is(err, plumbing.ErrReferenceNotFound) {
			continue
		}
		if err != nil || found != nil || ref.Name().IsTag() {
			return nil
		}
		found, err = repo.CommitObject(ref.Hash())
		if err != nil {
			return nil
		}
	}
	return found
}

func resolveLocalRevision(repo *git.Repository, ref string) (string, bool, bool) {
	plain := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(ref, "^{tree}"), "^{commit}"), "^{}")
	if plain != "HEAD" && plain == ref && !strings.ContainsAny(ref, "~^") && !plumbing.IsHash(ref) {
		if commit := localCommit(repo, ref); commit != nil {
			return commit.Hash.String(), true, true
		}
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

func openLocalRepository(dir string) (*git.Repository, bool) {
	repo, err := git.PlainOpenWithOptions(dir, &git.PlainOpenOptions{DetectDotGit: true, EnableDotGitCommonDir: true})
	if errors.Is(err, git.ErrUnsupportedExtensionRepositoryFormatVersion) || errors.Is(err, git.ErrUnknownExtension) {
		repo, err = openWorktreeConfig(dir)
	}
	if err != nil {
		return nil, false
	}
	cfg, err := repo.Config()
	if err != nil || cfg.Core.IsBare || cfg.Raw.Section("extensions").Option("refstorage") != "" || cfg.Raw.Section("extensions").Option("objectformat") == "sha256" {
		return nil, false
	}
	return repo, true
}
