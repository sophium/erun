package registry

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/google/go-github/v74/github"

	"github.com/sophium/erun/erun-common/base/core"
)

func IsGHCRRegistry(registry string) bool {
	registry = strings.ToLower(strings.TrimSpace(registry))
	return registry == "ghcr.io" || strings.HasPrefix(registry, "ghcr.io/")
}

func CaptureGHCommand(args ...string) (string, error) {
	if token, handled := GitHubToken(""); handled && (os.Getenv("GH_HOST") == "" || os.Getenv("GH_HOST") == "github.com") {
		if token == "" {
			return "", fmt.Errorf("no github.com account configured")
		}
		if slices.Equal(args, []string{"auth", "token"}) || slices.Equal(args, []string{"auth", "token", "-h", "github.com"}) {
			return token, nil
		}
		if slices.Equal(args, []string{"api", "user", "--jq", ".login"}) {
			return githubLogin(token)
		}
	}
	if !core.HasBinaryOverride("gh") {
		return "", fmt.Errorf("cannot resolve GitHub credentials in process, configure GH_TOKEN or set ERUN_GH_BIN for a custom client")
	}
	cmd := core.Command("gh", args...)
	output, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(output), nil
}

func githubLogin(token string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client := github.NewClient(nil).WithAuthToken(token)
	user, _, err := client.Users.Get(ctx, "")
	if err != nil {
		return "", err
	}
	if user.GetLogin() == "" {
		return "", fmt.Errorf("GitHub did not return a user login")
	}
	return user.GetLogin(), nil
}
