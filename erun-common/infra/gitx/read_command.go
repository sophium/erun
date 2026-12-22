package gitx

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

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
		files, ok := localUntracked(dir)
		if !ok || len(files) == 0 {
			return "", ok
		}
		sort.Strings(files)
		return strings.Join(files, "\x00") + "\x00", true
	case slices.Equal(args, []string{"rev-parse", "--verify", "--quiet", "HEAD"}):
		hash, found, ok := LocalRevision(dir, "HEAD")
		return hash + "\n", ok && found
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
	case len(args) == 3 && args[0] == "merge-base" && args[1] == "HEAD":
		base, ok := LocalMergeBase(dir, args[1], args[2])
		return base + "\n", ok
	case len(args) == 3 && args[0] == "rev-list" && args[1] == "--count" && strings.HasSuffix(args[2], "..HEAD"):
		base := strings.TrimSuffix(args[2], "..HEAD")
		if plumbing.IsHash(base) {
			count, ok := LocalAhead(dir, base, "HEAD")
			return strconv.Itoa(count) + "\n", ok
		}
	case slices.Equal(args, []string{"symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"}):
		repo, ok := LocalRepository(dir)
		if !ok {
			return "", false
		}
		ref, err := repo.Reference("refs/remotes/origin/HEAD", false)
		if err == nil && ref.Type() == plumbing.SymbolicReference && ref.Target().IsRemote() {
			short := ref.Target().Short()
			for _, other := range []string{"refs/heads/", "refs/tags/", "refs/"} {
				if _, err := repo.Reference(plumbing.ReferenceName(other+short), false); err != plumbing.ErrReferenceNotFound {
					return "", false
				}
			}
			return short + "\n", true
		}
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
		ref, err := repo.Reference(plumbing.ReferenceName(args[3]), false)
		if err == plumbing.ErrReferenceNotFound || (err == nil && ref.Type() == plumbing.HashReference) {
			return plumbing.ErrReferenceNotFound
		}
		return nil
	}
	_, err := repo.Head()
	missing := "HEAD"
	switch err {
	case plumbing.ErrReferenceNotFound:
		if quietHead {
			return err
		}
	case nil:
		if quietHead {
			return nil
		}
		missing = args[2]
		// go-git rejects lower-case pseudo-refs. Check the literal path
		// separately for these fixed candidate names before expanding refs.
		root, ok := LocalGitDir(dir)
		if !ok {
			return nil
		}
		if _, err := os.Stat(filepath.Join(root, missing)); !os.IsNotExist(err) {
			return nil
		}
		for _, rule := range plumbing.RefRevParseRules[1:] {
			if _, err := repo.Reference(plumbing.ReferenceName(fmt.Sprintf(rule, missing)), false); err != plumbing.ErrReferenceNotFound {
				return nil
			}
		}
	default:
		return nil
	}
	if stderr != nil {
		fmt.Fprintf(stderr, "fatal: Not a valid object name %s\n", missing)
	}
	return plumbing.ErrReferenceNotFound
}
