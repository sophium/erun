package gitx

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

func TestReleaseObjectsMatchGit(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("requires Git reference implementation")
	}
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "empty"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("ERUN_GIT_BIN", "")
	run := func(input string, args ...string) string {
		t.Helper()
		cmd := exec.Command(git, append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s %v", args, out, err)
		}
		return strings.TrimSpace(string(out))
	}
	run("", "init", "-q")
	run("", "commit", "-q", "--allow-empty", "-m", "original")
	first := run("", "rev-parse", "HEAD")
	run("", "commit", "-q", "--allow-empty", "-m", "heading\nmore\n\nbody")
	head := run("", "rev-parse", "HEAD")
	run("", "tag", "-a", "v1", "-m", "tag title\ncontinuation\n\ndetails")
	wantTag := run("", "for-each-ref", "--format=%(contents:subject)", "refs/tags/v1")
	wantSubject := run("", "show", "-s", "--format=%s", head)
	const data = `{"holder":"test"}`
	wantBlob := run(data, "hash-object", "--stdin")
	fetch := filepath.Join(dir, ".git", "FETCH_HEAD")
	if err := os.WriteFile(fetch, []byte(first+"\t\tbranch 'main' of local\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	branch := run("", "branch", "--show-current")
	run("", "remote", "add", "origin", "https://example.invalid/team/project")
	run("", "update-ref", "refs/remotes/origin/main", first)
	run("", "branch", "--set-upstream-to=origin/main", branch)
	run("", "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	assertReviewMetadata(t, dir, head, first, run)
	run("", "symbolic-ref", "--delete", "refs/remotes/origin/HEAD")
	assertMissingCandidates(t, dir)
	assertAbbreviation(t, dir, run)
	t.Setenv("PATH", dir)
	assertLocalRemotes(t, dir, first, head, branch)
	assertFetchedRange(t, dir, first, head, wantSubject)
	assertSubjects(t, dir, head, wantSubject, wantTag)
	assertFetchedHistory(t, dir, first, head)
	assertBlob(t, dir, data, wantBlob, run)
	if err := os.WriteFile(fetch, []byte(first+"\t\tlocal\n"+head+"\t\tother\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := LocalAncestor(dir, first, "FETCH_HEAD"); ok {
		t.Fatal("guessed a multi-head fetch")
	}
}

func TestLocalSettingsWithoutTools(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ERUN_GIT_BIN", "")
	t.Setenv("PATH", dir)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	global := filepath.Join(dir, "global")
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	if err := os.WriteFile(global, []byte(`[user]
 name = Alice
 email = global@example.com
[url "git@example.com:"]
 insteadOf = team:
[url "ssh://example.org/"]
 insteadOf = team:demo/
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := git.PlainInit(dir, false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "config"), []byte(`[user]
 email = local@example.com
[extensions]
 worktreeConfig = true
[remote "origin"]
 url = team:demo/project.git
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := gitConfigValue(dir, "user.email"); got != "local@example.com" {
		t.Fatal(got)
	}
	if got := gitConfigValue(dir, "user.name"); got != "Alice" {
		t.Fatal(got)
	}
	if got, ok := LocalOrigin(dir); !ok || got != "ssh://example.org/project.git" {
		t.Fatal(got, ok)
	}
	assertConfigOverrides(t, dir, global)
}

func TestLinkedWorktreeConfigWithoutGit(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ERUN_GIT_BIN", "")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("PATH", dir)
	if _, err := git.PlainInit(dir, false); err != nil {
		t.Fatal(err)
	}
	assertUnbornHead(t, dir)
	meta := filepath.Join(dir, ".git", "worktrees", "other")
	if err := os.MkdirAll(meta, 0o700); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	for path, body := range map[string]string{
		filepath.Join(dir, ".git", "config"):          "[extensions]\n worktreeConfig = true\n",
		filepath.Join(dir, ".git", "config.worktree"): "[user]\n name = first\n",
		filepath.Join(other, ".git"):                  "gitdir: " + meta + "\n",
		filepath.Join(meta, "HEAD"):                   "ref: refs/heads/other\n",
		filepath.Join(meta, "commondir"):              "../..\n",
		filepath.Join(meta, "config.worktree"):        "[user]\n name = second\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string]string{dir: "first", other: "second"} {
		if got, ok := localOption(path, "user", "name"); !ok || got != want {
			t.Fatalf("got %q handled %v want %q", got, ok, want)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[extensions]\n worktreeConfig = true\n unknown = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := LocalRepository(other); ok {
		t.Fatal("unrecognized extension accepted")
	}
}

func assertUnbornHead(t *testing.T, dir string) {
	t.Helper()
	var stderr bytes.Buffer
	if err := GitCommandRunner(dir, nil, &stderr, "rev-parse", "--verify", "--quiet", "HEAD"); !errors.Is(err, plumbing.ErrReferenceNotFound) || stderr.Len() != 0 {
		t.Fatalf("%v %q", err, stderr.String())
	}
}

func assertConfigOverrides(t *testing.T, dir, global string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, ".git", "config.worktree"), []byte("[user]\n email = tree@example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := gitConfigValue(dir, "user.email"); got != "tree@example.com" {
		t.Fatal(got)
	}
	if err := os.WriteFile(global, []byte("[includeIf \"gitdir:~/project/\"]\n path = other\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := LocalOrigin(dir); ok {
		t.Fatal("ignored conditional include")
	}
}

func assertBlob(t *testing.T, dir, data, wantBlob string, run func(string, ...string) string) {
	t.Helper()
	hash, handled, err := StoreBlob(dir, []byte(data))
	if !handled || err != nil || hash != wantBlob {
		t.Fatal(hash, handled, err)
	}
	raw, handled, err := ReadBlob(dir, hash)
	if !handled || err != nil || !bytes.Equal(raw, []byte(data)) {
		t.Fatal(string(raw), handled, err)
	}
	if got := run("", "cat-file", "-p", hash); got != data {
		t.Fatal(got)
	}
}

func assertFetchedHistory(t *testing.T, dir, first, head string) {
	t.Helper()
	if yes, ok := LocalAncestor(dir, first, "HEAD"); !ok || !yes {
		t.Fatal("missed ancestor")
	}
	if yes, ok := LocalAncestor(dir, head, "FETCH_HEAD"); !ok || yes {
		t.Fatal("wrong fetched ancestry")
	}
	if count, ok := LocalAhead(dir, "FETCH_HEAD", "HEAD"); !ok || count != 1 {
		t.Fatal(count, ok)
	}
}

func assertSubjects(t *testing.T, dir, head, wantSubject, wantTag string) {
	t.Helper()
	if subject, ok := LocalSubject(dir, head, false); !ok || subject != wantSubject {
		t.Fatalf("subject %q want %q", subject, wantSubject)
	}
	if subject, ok := LocalSubject(dir, "v1", true); !ok || subject != wantTag {
		t.Fatalf("tag %q want %q", subject, wantTag)
	}
}

func assertFetchedRange(t *testing.T, dir, first, head, wantSubject string) {
	t.Helper()
	if sha, found, ok := LocalRevision(dir, "origin/main"); !ok || !found || sha != first {
		t.Fatal(sha, found, ok)
	}
	if entries, ok := LocalRange(dir, "FETCH_HEAD..HEAD"); !ok || len(entries) != 1 || entries[0].Hash != head || entries[0].Subject != wantSubject {
		t.Fatal(entries, ok)
	}
}

func assertLocalRemotes(t *testing.T, dir, first, head, branch string) {
	t.Helper()
	if name, ok := LocalContainingRemote(dir, first); !ok || name != "origin/main" {
		t.Fatal(name, ok)
	}
	if name, ok := LocalContainingRemote(dir, head); !ok || name != "" {
		t.Fatal(name, ok)
	}
	if upstream, ok := LocalTrackingBranch(dir, branch); !ok || upstream != "origin/main" {
		t.Fatal(upstream, ok)
	}
}

func assertAbbreviation(t *testing.T, dir string, run func(string, ...string) string) {
	t.Helper()
	for _, setting := range []string{"auto", "12", "no", "4"} {
		if setting == "12" {
			run("", "repack", "-adq")
		}
		run("", "config", "core.abbrev", setting)
		want := run("", "rev-parse", "--short", "HEAD")
		t.Run(setting, func(t *testing.T) {
			t.Setenv("PATH", dir)
			if got, ok := LocalShortCommit(dir, "HEAD"); !ok || got != want {
				t.Fatalf("got %q (%t), want %q", got, ok, want)
			}
		})
	}
}

func assertMissingCandidates(t *testing.T, dir string) {
	t.Helper()
	t.Run("absent review candidates", func(t *testing.T) {
		t.Setenv("PATH", dir)
		var stderr bytes.Buffer
		if err := GitCommandRunner(dir, nil, &stderr, "merge-base", "HEAD", "origin/develop"); !errors.Is(err, plumbing.ErrReferenceNotFound) || stderr.String() != "fatal: Not a valid object name origin/develop\n" {
			t.Fatalf("%v %q", err, stderr.String())
		}
		stderr.Reset()
		if err := GitCommandRunner(dir, nil, &stderr, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); !errors.Is(err, plumbing.ErrReferenceNotFound) || stderr.Len() != 0 {
			t.Fatalf("%v %q", err, stderr.String())
		}
	})
}

func assertReviewMetadata(t *testing.T, dir, head, first string, run func(string, ...string) string) {
	t.Helper()
	for _, args := range [][]string{{"remote", "get-url", "origin"}, {"rev-parse", "--verify", "--quiet", "HEAD"}, {"rev-parse", "--short", head}, {"rev-parse", "--verify", first + "^{commit}"}, {"merge-base", "HEAD", "origin/main"}, {"rev-list", "--count", first + "..HEAD"}, {"symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"}} {
		want := run("", args...) + "\n"
		t.Run(args[0], func(t *testing.T) {
			t.Setenv("PATH", dir)
			var out bytes.Buffer
			if err := GitCommandRunner(dir, &out, nil, args...); err != nil || out.String() != want {
				t.Fatalf("%v got %q %v want %q", args, out.String(), err, want)
			}
		})
	}
}
