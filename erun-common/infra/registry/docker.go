package registry

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/sophium/erun/erun-common/base/core"

	"github.com/docker/cli/cli/command"
	"github.com/docker/cli/cli/command/builder"
	"github.com/docker/cli/cli/command/container"
	"github.com/docker/cli/cli/command/image"
	"github.com/docker/cli/cli/command/manifest"
	dockerregistry "github.com/docker/cli/cli/command/registry"
	"github.com/docker/cli/cli/command/system"
	"github.com/docker/cli/cli/flags"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Docker initializes shared CLI configuration under a lock, then runs the
// requested operation with its own streams, cancellation and daemon client.
var dockerInit sync.Mutex

func Docker(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if core.HasBinaryOverride("docker") {
		cmd := core.CommandContext(ctx, "docker", args...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
		if stderr == nil {
			var detail strings.Builder
			cmd.Stderr = &detail
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("%w: %s", err, strings.TrimSpace(detail.String()))
			}
			return nil
		}
		return cmd.Run()
	}
	if len(args) == 0 {
		return fmt.Errorf("missing Docker operation")
	}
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
	defer api.Close()
	if err = command.WithAPIClient(api)(cli); err != nil {
		return err
	}
	if cli.DockerEndpoint().Host == "" {
		return fmt.Errorf("cannot resolve Docker endpoint")
	}

	var cmd *cobra.Command
	rest := args[1:]
	switch args[0] {
	case "container", "builder":
		if len(rest) < 1 || rest[0] != "prune" {
			return fmt.Errorf("unsupported Docker operation")
		}
		if args[0] == "container" {
			cmd = container.NewPruneCommand(cli)
		} else {
			cmd = builder.NewPruneCommand(cli)
		}
		rest = rest[1:]
	case "image", "network":
		if args[0] == "image" && len(rest) > 0 && rest[0] == "prune" {
			cmd = image.NewPruneCommand(cli)
			rest = rest[1:]
			break
		}
		if args[0] == "image" && len(rest) > 1 && rest[0] == "rm" {
			cmd = image.NewRemoveCommand(cli)
			rest = rest[1:]
			break
		}
		if len(rest) < 2 || rest[0] != "inspect" {
			return fmt.Errorf("unsupported Docker operation")
		}
		cmd = system.NewInspectCommand(cli)
		rest = append([]string{"--type", args[0]}, rest[1:]...)
	case "info":
		// The CLI info command enumerates plugin executables even for this
		// single server field. Query the engine directly instead.
		if len(rest) != 2 || rest[0] != "-f" || rest[1] != "{{.DockerRootDir}}" {
			return fmt.Errorf("unsupported Docker info format")
		}
		info, err := api.Info(ctx)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(stdout, info.DockerRootDir)
		return err
	case "system":
		if len(rest) == 0 || rest[0] != "df" {
			return fmt.Errorf("unsupported Docker system operation")
		}
		cmd = system.NewSystemCommand(cli)
	case "inspect":
		cmd = system.NewInspectCommand(cli)
	case "tag":
		cmd = image.NewTagCommand(cli)
	case "pull":
		cmd = image.NewPullCommand(cli)
	case "push":
		cmd = image.NewPushCommand(cli)
	case "manifest":
		cmd = manifest.NewManifestCommand(cli)
	case "version":
		cmd = system.NewVersionCommand(cli)
	case "login":
		cmd = dockerregistry.NewLoginCommand(cli)
	case "run":
		cmd = container.NewRunCommand(cli)
	case "rm":
		cmd = container.NewRmCommand(cli)
	case "logs":
		cmd = container.NewLogsCommand(cli)
	default:
		return fmt.Errorf("unsupported Docker operation %q", args[0])
	}
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.SetArgs(rest)
	return cmd.ExecuteContext(ctx)
}
