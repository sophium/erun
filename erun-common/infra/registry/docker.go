package registry

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/docker/cli/cli/config/types"
	engineregistry "github.com/docker/docker/api/types/registry"

	"github.com/sophium/erun/erun-common/base/core"

	"github.com/docker/cli/cli/command"
	"github.com/docker/cli/cli/command/commands"
	"github.com/docker/cli/cli/flags"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Docker initializes shared CLI configuration under a lock, then runs the
// requested operation with its own streams, cancellation and daemon client.
var dockerInit sync.Mutex

// Keep SDK logins in memory. Persisting them through the CLI config would
// invoke a credential helper or write an unencrypted token to disk.
var desktopLogins = map[string]types.AuthConfig{}

func Docker(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if core.HasBinaryOverride("docker") {
		return dockerOverride(ctx, args, stdin, stdout, stderr)
	}
	if len(args) == 0 {
		return fmt.Errorf("missing Docker operation")
	}
	if !supportedDockerOperation(args) {
		return fmt.Errorf("unsupported Docker operation %q", args[0])
	}
	return withDocker(ctx, stdin, stdout, stderr, func(cli *command.DockerCli) error {
		if core.DesktopPolicyEnabled() && args[0] == "login" {
			return desktopLogin(ctx, cli, args, stdin)
		}
		return dispatchDocker(ctx, cli, args, cli.Out(), cli.Err())
	})
}

func withDocker(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, run func(*command.DockerCli) error) error {
	input, stdout, stderr := dockerStreams(stdin, stdout, stderr)
	cli, err := command.NewDockerCli(command.WithBaseContext(ctx), command.WithInputStream(input), command.WithOutputStream(stdout), command.WithErrorStream(stderr))
	if err != nil {
		return err
	}
	dockerInit.Lock()
	opts := flags.NewClientOptions()
	fs := pflag.NewFlagSet("docker", pflag.ContinueOnError)
	opts.InstallFlags(fs)
	opts.SetDefaultOptions(fs)
	opts.ConfigDir = ""
	err = cli.Initialize(opts)
	dockerInit.Unlock()
	if err != nil {
		return err
	}
	// Client() may terminate its caller on initialization failures. Create
	// the API client with the error-returning constructor before dispatching.
	api, err := command.NewAPIClientFromFlags(opts, cli.ConfigFile())
	if err != nil {
		return err
	}
	defer func() { _ = api.Close() }()
	if err = command.WithAPIClient(api)(cli); err != nil {
		return err
	}
	if cli.DockerEndpoint().Host == "" {
		return fmt.Errorf("cannot resolve Docker endpoint")
	}

	if core.DesktopPolicyEnabled() {
		// The CLI library otherwise discovers and starts docker-credential-* binaries.
		cfg := cli.ConfigFile()
		cfg.CredentialsStore = ""
		cfg.CredentialHelpers = nil
		dockerInit.Lock()
		maps.Copy(cfg.GetAuthConfigs(), desktopLogins)
		dockerInit.Unlock()
	}
	return run(cli)
}

func supportedDockerOperation(args []string) bool {
	switch args[0] {
	case "system":
		return len(args) > 1 && args[1] == "df"
	case "container", "builder":
		return len(args) > 1 && args[1] == "prune"
	case "image":
		return len(args) > 1 && slices.Contains([]string{"prune", "inspect", "rm"}, args[1])
	case "network":
		return len(args) > 2 && args[1] == "inspect"
	case "info", "inspect", "tag", "pull", "push", "manifest", "version", "login", "run", "rm", "logs":
		return true
	}
	return false
}

func dockerOverride(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	cmd := core.CommandContext(ctx, "docker", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	if stderr == nil {
		var detail strings.Builder
		cmd.Stderr = &detail
		if err := cmd.Run(); err != nil {
			if detail.Len() == 0 {
				return err
			}
			return fmt.Errorf("%w: %s", err, strings.TrimSpace(detail.String()))
		}
		return nil
	}
	return cmd.Run()
}

func dockerStreams(stdin io.Reader, stdout, stderr io.Writer) (io.ReadCloser, io.Writer, io.Writer) {
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	input := io.NopCloser(stdin)
	if file, ok := stdin.(*os.File); ok {
		input = file
	}
	return input, stdout, stderr
}

func dispatchDocker(ctx context.Context, cli *command.DockerCli, args []string, stdout, stderr io.Writer) error {
	if args[0] == "info" {
		rest := args[1:]
		// The CLI info command enumerates plugin executables even for this
		// single server field. Only expose the two fields needed by disk checks.
		if len(rest) != 2 || rest[0] != "-f" || (rest[1] != "{{.DockerRootDir}}" && rest[1] != "{{.OperatingSystem}}") {
			return fmt.Errorf("unsupported Docker info format")
		}
		info, err := cli.Client().Info(ctx)
		if err != nil {
			return err
		}
		field := info.DockerRootDir
		if rest[1] == "{{.OperatingSystem}}" {
			field = info.OperatingSystem
		}
		_, err = fmt.Fprintln(stdout, field)
		return err
	}
	cmd := &cobra.Command{Use: "docker", SilenceUsage: true, SilenceErrors: true}
	commands.AddCommands(cmd, cli)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.SetArgs(args)
	return cmd.ExecuteContext(ctx)
}

func desktopLogin(ctx context.Context, cli *command.DockerCli, args []string, in io.Reader) error {
	if len(args) != 5 || args[2] != "-u" || args[4] != "--password-stdin" || in == nil {
		return fmt.Errorf("expected a registry, username and password on stdin")
	}
	data, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	auth := types.AuthConfig{Username: args[3], ServerAddress: args[1], Password: strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")}
	result, err := cli.Client().RegistryLogin(ctx, engineregistry.AuthConfig{Username: auth.Username, ServerAddress: auth.ServerAddress, Password: auth.Password})
	if err != nil {
		return err
	}
	if result.IdentityToken != "" {
		auth.Password = ""
		auth.IdentityToken = result.IdentityToken
	}
	dockerInit.Lock()
	desktopLogins[args[1]] = auth
	dockerInit.Unlock()
	_, err = fmt.Fprintln(cli.Out(), result.Status)
	return err
}
