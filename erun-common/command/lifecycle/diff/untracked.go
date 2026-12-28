package diff

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/base/seam/gitcmd"
	"github.com/sophium/erun/erun-common/infra/gitx"
)

// Untracked content costs one git process and the whole file per path, and a
// working tree can hold thousands of untracked files totalling gigabytes. Past
// these bounds a file is still listed as added, with the reason its content is
// not shown.
const (
	maxUntrackedContentFiles = 200
	// The reasons in admit name these two limits; keep them in step.
	maxUntrackedFileBytes    = 1 << 20
	maxUntrackedContentBytes = 8 << 20
)

type checkoutGroup struct {
	previous *gitx.PreviousCheckout
	result   model.PreviouslyIgnored
}

func newCheckoutGroup(root string, options model.DiffOptions) *checkoutGroup {
	if !options.GroupPreviouslyIgnored {
		return nil
	}
	previous := gitx.ReadPreviousCheckout(root)
	if previous == nil {
		return nil
	}
	return &checkoutGroup{previous: previous, result: model.PreviouslyIgnored{From: previous.From, To: previous.To, Checkout: previous.ID, Included: options.IncludeCheckout == previous.ID}}
}

func (g *checkoutGroup) separate(file string) bool {
	if g == nil || !g.previous.Matches(file) {
		return false
	}
	g.result.Paths = append(g.result.Paths, file)
	return !g.result.Included
}

// appendUntrackedGitDiff returns the untracked paths whose content it left out,
// each with the reason.
func appendUntrackedGitDiff(projectRoot string, rawDiff *bytes.Buffer, runGit gitcmd.GitCommandRunnerFunc, group *checkoutGroup) (map[string]string, error) {
	untrackedOutput := new(bytes.Buffer)
	untrackedStderr := new(bytes.Buffer)
	if err := runGit(projectRoot, untrackedOutput, untrackedStderr, "ls-files", "--others", "--exclude-standard", "-z"); err != nil {
		return nil, fmt.Errorf("git ls-files: %w%s", err, core.FormatGitCommandStderr(untrackedStderr.String()))
	}
	omitted := map[string]string{}
	budget := untrackedContentBudget{}
	for _, file := range splitNULTerminated(untrackedOutput.String()) {
		if file == "" || group.separate(file) {
			continue
		}
		if reason := budget.admit(untrackedFileSize(projectRoot, file)); reason != "" {
			omitted[file] = reason
			appendRawDiff(rawDiff, fmt.Sprintf("diff --git a/%s b/%s\nnew file mode 100644\n", file, file))
			continue
		}
		fileDiff := new(bytes.Buffer)
		fileStderr := new(bytes.Buffer)
		err := runGit(projectRoot, fileDiff, fileStderr, "diff", "--no-color", "--no-ext-diff", "--no-index", "--", "/dev/null", file)
		if err != nil && fileDiff.Len() == 0 {
			return nil, fmt.Errorf("git diff untracked %s: %w%s", file, err, core.FormatGitCommandStderr(fileStderr.String()))
		}
		appendRawDiff(rawDiff, fileDiff.String())
	}
	return omitted, nil
}

// An unreadable size reads as 0, leaving git to report the file as it finds it.
func untrackedFileSize(projectRoot, file string) int64 {
	info, err := os.Lstat(filepath.Join(projectRoot, file))
	if err != nil {
		return 0
	}
	return info.Size()
}

type untrackedContentBudget struct {
	files int
	bytes int64
}

// admit returns "" when a file of size fits and counts it, else why it does not.
func (b *untrackedContentBudget) admit(size int64) string {
	switch {
	case size > maxUntrackedFileBytes:
		return fmt.Sprintf("%.2f MiB, over the 1 MiB per-file limit for untracked content", float64(size)/(1<<20))
	case b.files >= maxUntrackedContentFiles:
		return fmt.Sprintf("only the first %d untracked files show their content", maxUntrackedContentFiles)
	case b.bytes+size > maxUntrackedContentBytes:
		return "untracked content past the first 8 MiB is not shown"
	}
	b.files++
	b.bytes += size
	return ""
}

func markOmittedContent(files []model.DiffFile, omitted map[string]string) {
	if len(omitted) == 0 {
		return
	}
	for i := range files {
		if reason, ok := omitted[files[i].Path]; ok {
			files[i].ContentOmitted = reason
		}
	}
}

func (g *checkoutGroup) summary() *model.PreviouslyIgnored {
	if g == nil || len(g.result.Paths) == 0 {
		return nil
	}
	return &g.result
}
