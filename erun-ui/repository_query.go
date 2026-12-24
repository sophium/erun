package main

import (
	"context"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/google/go-github/v74/github"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/infra/gitx"
	"github.com/sophium/erun/erun-common/infra/registry"
)

// desktopRepositoryQuery only accepts the argument shapes used by the issue
// monitor and claim-label provisioning. Never retry a failed write through gh.
func desktopRepositoryQuery(ctx context.Context, dir, name string, args []string) (string, bool, error) {
	if core.HasBinaryOverride(name) {
		return "", false, nil
	}
	if name == "git" && slices.Equal(args, []string{"rev-parse", "--abbrev-ref", "HEAD"}) {
		return desktopBranch(dir)
	}
	if name != "gh" || os.Getenv("GH_HOST") != "" && os.Getenv("GH_HOST") != "github.com" {
		return "", false, nil
	}
	token, ok := registry.GitHubToken("")
	if !ok {
		return "", false, nil
	}
	if token == "" {
		return "", true, errors.New("no github.com account configured")
	}
	return desktopGitHubQuery(ctx, github.NewClient(nil).WithAuthToken(token), dir, args)
}

func desktopGitHubQuery(ctx context.Context, c *github.Client, dir string, args []string) (string, bool, error) {
	if len(args) == 7 && args[0] == "issue" && args[1] == "view" && slices.Equal(args[3:], []string{"--json", "title", "-q", ".title"}) {
		return desktopIssueTitle(ctx, c, dir, args[2])
	}
	if slices.Equal(args, []string{"label", "list", "--repo", "sophium/erun", "--limit", "100", "--json", "name", "-q", ".[].name"}) {
		return desktopLabels(ctx, c)
	}
	if len(args) == 9 && slices.Equal(args[:2], []string{"label", "create"}) && slices.Equal(args[3:6], []string{"--repo", "sophium/erun", "--color"}) && args[7] == "--description" {
		_, _, err := c.Issues.CreateLabel(ctx, "sophium", "erun", &github.Label{Name: &args[2], Color: &args[6], Description: &args[8]})
		return "", true, err
	}
	return "", false, nil
}

func desktopBranch(dir string) (string, bool, error) {
	if repo, ok := gitx.LocalRepository(dir); ok {
		head, err := repo.Head()
		if err != nil {
			return "", true, err
		}
		if !head.Name().IsBranch() {
			return "HEAD", true, nil
		}
		return head.Name().Short(), true, nil
	}
	return "", false, nil
}

func desktopIssueTitle(ctx context.Context, c *github.Client, dir, number string) (string, bool, error) {
	owner, repo, ok := gitx.GitHubRepository(dir)
	if !ok {
		return "", false, nil
	}
	n, err := strconv.Atoi(number)
	if err != nil {
		return "", true, err
	}
	issue, _, err := c.Issues.Get(ctx, owner, repo, n)
	if err != nil {
		return "", true, err
	}
	return issue.GetTitle(), true, nil
}

func desktopLabels(ctx context.Context, c *github.Client) (string, bool, error) {
	labels, _, err := c.Issues.ListLabels(ctx, "sophium", "erun", &github.ListOptions{PerPage: 100})
	if err != nil {
		return "", true, err
	}
	names := make([]string, 0, len(labels))
	for _, label := range labels {
		names = append(names, label.GetName())
	}
	return strings.Join(names, "\n"), true, nil
}
