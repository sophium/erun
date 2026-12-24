package gitx

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	gitconfig "github.com/go-git/go-git/v5/config"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage/filesystem"
)

// StoreBlob writes an unfiltered object, matching hash-object -w --stdin.
// A handled error is terminal so a failed write isn't replayed in another store.
func StoreBlob(dir string, data []byte) (string, bool, error) {
	repo, ok := LocalRepository(dir)
	if !ok {
		return "", false, nil
	}
	obj := repo.Storer.NewEncodedObject()
	obj.SetType(plumbing.BlobObject)
	obj.SetSize(int64(len(data)))
	w, err := obj.Writer()
	if err != nil {
		return "", true, err
	}
	_, err = w.Write(data)
	closeErr := w.Close()
	if err = errors.Join(err, closeErr); err != nil {
		return "", true, err
	}
	hash, err := repo.Storer.SetEncodedObject(obj)
	if err != nil {
		return "", true, err
	}
	return hash.String(), true, nil
}

func ReadBlob(dir, rev string) ([]byte, bool, error) {
	repo, ok := LocalRepository(dir)
	if !ok {
		return nil, false, nil
	}
	var hash plumbing.Hash
	switch {
	case plumbing.IsHash(rev):
		hash = plumbing.NewHash(rev)
	case strings.HasPrefix(rev, "refs/") && plumbing.ReferenceName(rev).Validate() == nil:
		ref, err := repo.Reference(plumbing.ReferenceName(rev), true)
		if err != nil {
			return nil, true, err
		}
		hash = ref.Hash()
	default:
		return nil, false, nil
	}
	blob, err := repo.BlobObject(hash)
	if err != nil {
		return nil, true, err
	}
	r, err := blob.Reader()
	if err != nil {
		return nil, true, err
	}
	data, err := io.ReadAll(r)
	return data, true, errors.Join(err, r.Close())
}

// A single explicit branch fetch produces one mergeable FETCH_HEAD line.
// Multi-head fetches and alternate object histories require Git's parser.
func fetchedCommit(repo *git.Repository) *object.Commit {
	storage, ok := repo.Storer.(*filesystem.Storage)
	if !ok {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(storage.Filesystem().Root(), "FETCH_HEAD"))
	if err != nil {
		return nil
	}
	line := strings.TrimSuffix(string(data), "\n")
	hash, _, ok := strings.Cut(line, "\t\t")
	if !ok || strings.Contains(line, "\n") || !plumbing.IsHash(hash) {
		return nil
	}
	commit, _ := repo.CommitObject(plumbing.NewHash(hash))
	return commit
}

func LocalAncestor(dir, sha, tip string) (bool, bool) {
	if !plumbing.IsHash(sha) {
		return false, false
	}
	repo, ok := historyRepository(dir)
	if !ok {
		return false, false
	}
	left, err := repo.CommitObject(plumbing.NewHash(sha))
	if err != nil {
		return false, false
	}
	right := localCommit(repo, tip)
	if right == nil {
		return false, false
	}
	yes, err := left.IsAncestor(right)
	return yes, err == nil
}

func LocalSubject(dir, rev string, tag bool) (string, bool) {
	repo, ok := historyRepository(dir)
	if !ok {
		return "", false
	}
	if tag {
		name := plumbing.NewTagReferenceName(rev)
		if name.Validate() != nil {
			return "", false
		}
		ref, err := repo.Reference(name, true)
		if err != nil {
			return "", false
		}
		if annotation, err := repo.TagObject(ref.Hash()); err == nil {
			return messageSubject(annotation.Message)
		}
		rev = ref.Hash().String()
	}
	c := localCommit(repo, rev)
	if c == nil || c.Encoding != "" && !strings.EqualFold(string(c.Encoding), "UTF-8") {
		return "", false
	}
	return messageSubject(c.Message)
}

func messageSubject(message string) (string, bool) {
	if !utf8.ValidString(message) || strings.ContainsRune(message, 0) {
		return "", false
	}
	var lines []string
	for _, line := range strings.Split(message, "\n") {
		line = strings.TrimRight(line, " \t\r")
		if line == "" {
			if len(lines) > 0 {
				break
			}
			continue
		}
		lines = append(lines, line)
	}
	return strings.TrimSpace(strings.Join(lines, " ")), true
}

type HistoryEntry struct{ Hash, Tree, Subject string }

// LocalRange discards partial walks so they cannot authorize clone cleanup.
func LocalRange(dir, spec string) ([]HistoryEntry, bool) {
	repo, ok := historyRepository(dir)
	if !ok {
		return nil, false
	}
	base, tip, ranged := strings.Cut(spec, "..")
	excluded := map[plumbing.Hash]bool{}
	if ranged {
		if base == "" || strings.HasPrefix(tip, ".") {
			return nil, false
		}
		left := localCommit(repo, base)
		if left == nil {
			return nil, false
		}
		if err := object.NewCommitPreorderIter(left, nil, nil).ForEach(func(c *object.Commit) error { excluded[c.Hash] = true; return nil }); err != nil {
			return nil, false
		}
	} else {
		tip = spec
	}
	return collectRange(repo, tip, excluded)
}

// LocalTrackingBranch handles a configured branch with a single matching
// fetch refspec. Leave missing, ambiguous or nonstandard mappings to Git.
func LocalTrackingBranch(dir, branch string) (string, bool) {
	repo, ok := LocalRepository(dir)
	if !ok {
		return "", false
	}
	cfg, err := repo.Config()
	if err != nil {
		return "", false
	}
	b := cfg.Branches[branch]
	if b == nil || !b.Merge.IsBranch() || b.Remote == "" {
		return "", false
	}
	name, ok := trackingName(cfg, b)
	if !ok {
		return "", false
	}
	if name.Validate() != nil {
		return "", false
	}
	return shortTrackingName(repo, name)
}

// LocalContainingRemote returns the first direct remote branch containing
// sha. An incomplete graph or a custom sort order must go through Git.
func LocalContainingRemote(dir, sha string) (string, bool) {
	if !plumbing.IsHash(sha) {
		return "", false
	}
	if order, ok := localOption(dir, "branch", "sort"); !ok || order != "" {
		return "", false
	}
	repo, ok := historyRepository(dir)
	if !ok {
		return "", false
	}
	base, err := repo.CommitObject(plumbing.NewHash(sha))
	if err != nil {
		return "", false
	}
	return remoteBranchesContaining(repo, base)
}

func containingBranch(repo *git.Repository, branches []*plumbing.Reference, base *object.Commit) (string, bool) {
	for _, r := range branches {
		tip, err := repo.CommitObject(r.Hash())
		if err != nil {
			return "", false
		}
		yes, err := base.IsAncestor(tip)
		if err != nil {
			return "", false
		}
		if yes {
			return r.Name().Short(), true
		}
	}
	return "", true
}

func trackingName(cfg *gitconfig.Config, b *gitconfig.Branch) (plumbing.ReferenceName, bool) {
	name := b.Merge
	if b.Remote != "." {
		remote := cfg.Remotes[b.Remote]
		if remote == nil || len(remote.Fetch) != 1 || !remote.Fetch[0].Match(name) {
			return "", false
		}
		name = remote.Fetch[0].Dst(name)
		if !name.IsRemote() {
			return "", false
		}
	}
	return name, true
}

func collectRange(repo *git.Repository, tip string, excluded map[plumbing.Hash]bool) ([]HistoryEntry, bool) {
	right := localCommit(repo, tip)
	if right == nil {
		return nil, false
	}
	var entries []HistoryEntry
	err := object.NewCommitIterCTime(right, excluded, nil).ForEach(func(c *object.Commit) error {
		subject, valid := messageSubject(c.Message)
		if !valid || c.Encoding != "" && !strings.EqualFold(string(c.Encoding), "UTF-8") {
			return errors.New("unsupported commit encoding")
		}
		entries = append(entries, HistoryEntry{c.Hash.String(), c.TreeHash.String(), subject})
		return nil
	})
	if err != nil {
		return nil, false
	}
	return entries, true
}

func shortTrackingName(repo *git.Repository, name plumbing.ReferenceName) (string, bool) {
	ref, err := repo.Reference(name, true)
	if err != nil {
		return "", false
	}
	short := name.Short()
	commit := localCommit(repo, short)
	if commit == nil || commit.Hash != ref.Hash() {
		return "", false
	}
	return short, true
}

func remoteBranchesContaining(repo *git.Repository, base *object.Commit) (string, bool) {
	refs, err := repo.References()
	if err != nil {
		return "", false
	}
	var branches []*plumbing.Reference
	if err := refs.ForEach(func(r *plumbing.Reference) error {
		if r.Name().IsRemote() && r.Type() == plumbing.HashReference && !strings.Contains(r.Name().String(), "->") {
			branches = append(branches, r)
		}
		return nil
	}); err != nil {
		return "", false
	}
	sort.Slice(branches, func(i, j int) bool { return branches[i].Name() < branches[j].Name() })
	return containingBranch(repo, branches, base)
}
