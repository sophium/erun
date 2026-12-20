package gitx

import (
	"strings"

	"github.com/go-git/go-git/v5/plumbing"

	"github.com/sophium/erun/erun-common/base/core"
)

func GitRemoteDefaultBranch(ctx core.Context, dir, remote string) (string, bool) {
	ctx.TraceCommand("", "git", "-C", dir, "symbolic-ref", "refs/remotes/"+remote+"/HEAD")
	if repo, ok := LocalRepository(dir); ok {
		prefix := "refs/remotes/" + remote + "/"
		ref, err := repo.Reference(plumbing.ReferenceName(prefix+"HEAD"), false)
		if err != nil || ref.Type() != plumbing.SymbolicReference || !strings.HasPrefix(ref.Target().String(), prefix) {
			return "", false
		}
		return strings.TrimPrefix(ref.Target().String(), prefix), true
	}
	output, err := core.Command("git", "-C", dir, "symbolic-ref", "refs/remotes/"+remote+"/HEAD").Output()
	if err != nil {
		return "", false
	}
	ref := strings.TrimSpace(string(output))
	prefix := "refs/remotes/" + remote + "/"
	if !strings.HasPrefix(ref, prefix) {
		return "", false
	}
	return strings.TrimPrefix(ref, prefix), true
}
