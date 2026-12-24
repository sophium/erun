package registry

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"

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

	return dispatchDocker(ctx, cli, args, stdout, stderr)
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
		// single server field. Query the engine directly instead.
		if len(rest) != 2 || rest[0] != "-f" || rest[1] != "{{.DockerRootDir}}" {
			return fmt.Errorf("unsupported Docker info format")
		}
		info, err := cli.Client().Info(ctx)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(stdout, info.DockerRootDir)
		return err
	}
	cmd := &cobra.Command{Use: "docker", SilenceUsage: true, SilenceErrors: true}
	commands.AddCommands(cmd, cli)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.SetArgs(args)
	return cmd.ExecuteContext(ctx)
}
