package gitx

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	git "github.com/go-git/go-git/v5"

	"github.com/go-git/go-git/v5/plumbing"
)

// Match only the exact queries used by the shared review and diff runners.
// Custom runners, actual patch formatting and mutating commands stay separate.
func localReadCommand(dir string, args []string) (string, bool) {
	if dir == "" {
		dir = "."
	}
	switch {
	case slices.Equal(args, []string{"remote", "get-url", "origin"}):
		origin, ok := LocalOrigin(dir)
		return origin + "\n", ok
	case slices.Equal(args, []string{"ls-files", "--others", "--exclude-standard", "-z"}):
		return untrackedOutput(dir)
	case slices.Equal(args, []string{"rev-parse", "--verify", "--quiet", "HEAD"}):
		hash, found, ok := LocalRevision(dir, "HEAD")
		return hash + "\n", ok && found
	case len(args) == 3 && args[0] == "rev-parse":
		return readCommitArg(dir, args)
	case len(args) == 3:
		return readHistoryArg(dir, args)
	case slices.Equal(args, []string{"symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"}):
		return readSymbolicOrigin(dir)
	}
	return "", false
}

// Missing review candidates are routine in single-branch clones and new
// repositories. Only report absence when all applicable ref lookups agree.
func missingReviewRef(dir string, stderr io.Writer, args []string) error {
	quietHead := slices.Equal(args, []string{"rev-parse", "--verify", "--quiet", "HEAD"})
	symbolic := slices.Equal(args, []string{"symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"})
	merge := len(args) == 3 && args[0] == "merge-base" && args[1] == "HEAD" &&
		slices.Contains([]string{"origin/HEAD", "origin/main", "origin/develop", "main", "develop"}, args[2])
	if !quietHead && !symbolic && !merge {
		return nil
	}
	if dir == "" {
		dir = "."
	}
	repo, ok := LocalRepository(dir)
	if !ok {
		return nil
	}
	if symbolic {
		return missingSymbolicOrigin(repo, args)
	}
	return reportMissingRevision(repo, dir, stderr, args, quietHead)
}

func reportMissingRevision(repo *git.Repository, dir string, stderr io.Writer, args []string, quietHead bool) error {
	_, err := repo.Head()
	missing := "HEAD"
	switch {
	case errors.Is(err, plumbing.ErrReferenceNotFound):
		if quietHead {
			return err
		}
	case err == nil:
		if quietHead {
			return nil
		}
		missing = args[2]
		if !absentCandidate(repo, dir, missing) {
			return nil
		}
	default:
		return nil
	}
	if stderr != nil {
		_, _ = fmt.Fprintf(stderr, "fatal: Not a valid object name %s\n", missing)
	}
	return plumbing.ErrReferenceNotFound
}

func missingSymbolicOrigin(repo *git.Repository, args []string) error {
	{
		ref, err := repo.Reference(plumbing.ReferenceName(args[3]), false)
		if errors.Is(err, plumbing.ErrReferenceNotFound) || (err == nil && ref.Type() == plumbing.HashReference) {
			return plumbing.ErrReferenceNotFound
		}
		return nil
	}
}

func readSymbolicOrigin(dir string) (string, bool) {
	repo, ok := LocalRepository(dir)
	if !ok {
		return "", false
	}
	ref, err := repo.Reference("refs/remotes/origin/HEAD", false)
	if err == nil && ref.Type() == plumbing.SymbolicReference && ref.Target().IsRemote() {
		short := ref.Target().Short()
		for _, other := range []string{"refs/heads/", "refs/tags/", "refs/"} {
			if _, err := repo.Reference(plumbing.ReferenceName(other+short), false); !errors.Is(err, plumbing.ErrReferenceNotFound) {
				return "", false
			}
		}
		return short + "\n", true
	}
	return "", false
}

func readHistoryArg(dir string, args []string) (string, bool) {
	switch {
	case len(args) == 3 && args[0] == "merge-base" && args[1] == "HEAD":
		base, ok := LocalMergeBase(dir, args[1], args[2])
		return base + "\n", ok
	case len(args) == 3 && args[0] == "rev-list" && args[1] == "--count" && strings.HasSuffix(args[2], "..HEAD"):
		base := strings.TrimSuffix(args[2], "..HEAD")
		if plumbing.IsHash(base) {
			count, ok := LocalAhead(dir, base, "HEAD")
			return strconv.Itoa(count) + "\n", ok
		}
	}
	return "", false
}

func readCommitArg(dir string, args []string) (string, bool) {
	switch {
	case len(args) == 3 && args[0] == "rev-parse" && args[1] == "--short":
		hash, ok := LocalShortCommit(dir, args[2])
		return hash + "\n", ok
	case len(args) == 3 && args[0] == "rev-parse" && args[1] == "--verify" && strings.HasSuffix(args[2], "^{commit}"):
		repo, ok := historyRepository(dir)
		if !ok {
			return "", false
		}
		commit := localCommit(repo, strings.TrimSuffix(args[2], "^{commit}"))
		if commit != nil {
			return commit.Hash.String() + "\n", true
		}
	}
	return "", false
}

func absentCandidate(repo *git.Repository, dir, missing string) bool {
	// go-git rejects lower-case pseudo-refs. Check the literal path
	// separately for these fixed candidate names before expanding refs.
	root, ok := LocalGitDir(dir)
	if !ok {
		return false
	}
	if _, err := os.Stat(filepath.Join(root, missing)); !os.IsNotExist(err) {
		return false
	}
	for _, rule := range plumbing.RefRevParseRules[1:] {
		if _, err := repo.Reference(plumbing.ReferenceName(fmt.Sprintf(rule, missing)), false); !errors.Is(err, plumbing.ErrReferenceNotFound) {
			return false
		}
	}
	return true
}

func untrackedOutput(dir string) (string, bool) {
	files, ok := localUntracked(dir)
	if !ok || len(files) == 0 {
		return "", ok
	}
	sort.Strings(files)
	return strings.Join(files, "\x00") + "\x00", true
}
