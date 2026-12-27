package registry

import (
	"context"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"time"

	"github.com/docker/cli/cli/command"
	"github.com/moby/buildkit/client"
	"github.com/moby/buildkit/session/auth/authprovider"
	"github.com/moby/buildkit/session/secrets/secretsprovider"
	"github.com/moby/buildkit/util/progress/progressui"
	"github.com/spf13/pflag"
	"github.com/tonistiigi/fsutil"
)

// Docker Engine multiplexes the BuildKit control and build session protocols
// over separate upgraded connections on the selected daemon.
func engineBuilder(ctx context.Context, cli *command.DockerCli) (*client.Client, error) {
	api := cli.Client()
	return client.New(ctx, "docker-daemon",
		client.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return api.DialHijack(ctx, "/grpc", "h2c", nil) }),
		client.WithSessionDialer(func(ctx context.Context, proto string, meta map[string][]string) (net.Conn, error) {
			return api.DialHijack(ctx, "/session", proto, meta)
		}))
}

func BuilderPlatforms(ctx context.Context) (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	platforms := map[string]bool{}
	err := withDocker(ctx, nil, io.Discard, io.Discard, func(cli *command.DockerCli) error {
		bk, err := engineBuilder(ctx, cli)
		if err != nil {
			return err
		}
		defer func() { _ = bk.Close() }()
		workers, err := bk.ListWorkers(ctx)
		if err != nil {
			return err
		}
		for _, w := range workers {
			for _, p := range w.Platforms {
				platforms[p.OS+"/"+p.Architecture] = true
			}
		}
		return nil
	})
	return platforms, err
}

func BuildImage(ctx context.Context, args []string, dir string, out io.Writer) error {
	opts, err := buildOptions(args, dir)
	if err != nil {
		return err
	}
	return withDocker(ctx, nil, io.Discard, out, func(cli *command.DockerCli) error {
		bk, err := engineBuilder(ctx, cli)
		if err != nil {
			return err
		}
		defer func() { _ = bk.Close() }()
		cfg := cli.ConfigFile()
		cfg.CredentialsStore = ""
		cfg.CredentialHelpers = nil
		opts.Session = append(opts.Session, authprovider.NewDockerAuthProvider(authprovider.DockerAuthProviderConfig{ConfigFile: cfg}))
		display, err := progressui.NewDisplay(out, progressui.PlainMode)
		if err != nil {
			return err
		}
		ch := make(chan *client.SolveStatus)
		done := make(chan error, 1)
		go func() { _, e := display.UpdateFrom(ctx, ch); done <- e }()
		_, err = bk.Solve(ctx, nil, opts, ch)
		displayErr := <-done
		if err != nil {
			return err
		}
		return displayErr
	})
}

func buildOptions(args []string, dir string) (client.SolveOpt, error) {
	opts := client.SolveOpt{Frontend: "dockerfile.v0", FrontendAttrs: map[string]string{}}
	if len(args) == 0 || args[0] != "build" {
		return opts, fmt.Errorf("expected Docker build")
	}
	f := pflag.NewFlagSet("build", pflag.ContinueOnError)
	f.SetOutput(io.Discard)
	file := f.StringP("file", "f", "Dockerfile", "")
	tag := f.StringP("tag", "t", "", "")
	output := f.String("output", "", "")
	buildArgs := f.StringArray("build-arg", nil, "")
	secrets := f.StringArray("secret", nil, "")
	f.StringArrayVar(&opts.AllowedEntitlements, "allow", nil, "")
	progress := f.String("progress", "plain", "")
	provenance := f.Bool("provenance", false, "")
	for _, key := range []string{"platform", "target", "cgroup-parent"} {
		f.String(key, "", "")
	}
	if err := f.Parse(args[1:]); err != nil {
		return opts, err
	}
	if !supportedBuildMode(f.Args(), *progress, *provenance) {
		return opts, fmt.Errorf("unsupported Docker build context or output mode")
	}
	if err := buildMounts(&opts, dir, *file); err != nil {
		return opts, err
	}
	if err := buildAttrs(&opts, f, *buildArgs); err != nil {
		return opts, err
	}
	if err := buildSecrets(&opts, dir, *secrets); err != nil {
		return opts, err
	}
	err := buildExport(&opts, *tag, *output)
	return opts, err
}

func buildMounts(opts *client.SolveOpt, dir, file string) error {
	if !filepath.IsAbs(file) {
		file = filepath.Join(dir, file)
	}
	root, err := fsutil.NewFS(dir)
	if err != nil {
		return err
	}
	dockerfile, err := fsutil.NewFS(filepath.Dir(file))
	if err != nil {
		return err
	}
	opts.LocalMounts = map[string]fsutil.FS{"context": root, "dockerfile": dockerfile}
	opts.FrontendAttrs["filename"] = filepath.Base(file)
	return nil
}

func buildAttrs(opts *client.SolveOpt, f *pflag.FlagSet, args []string) error {
	for _, key := range []string{"platform", "target", "cgroup-parent"} {
		if v := f.Lookup(key).Value.String(); v != "" {
			opts.FrontendAttrs[key] = v
		}
	}
	for _, arg := range args {
		key, value, ok := strings.Cut(arg, "=")
		if !ok || key == "" {
			return fmt.Errorf("invalid Docker build argument")
		}
		opts.FrontendAttrs["build-arg:"+key] = value
	}
	return nil
}

func buildSecrets(opts *client.SolveOpt, dir string, specs []string) error {
	if len(specs) == 0 {
		return nil
	}
	sources := make([]secretsprovider.Source, 0, len(specs))
	for _, spec := range specs {
		id, source, _ := strings.Cut(spec, ",")
		key, value, _ := strings.Cut(source, "=")
		if !strings.HasPrefix(id, "id=") || value == "" {
			return fmt.Errorf("invalid Docker secret source")
		}
		item := secretsprovider.Source{ID: strings.TrimPrefix(id, "id=")}
		switch key {
		case "env":
			item.Env = value
		case "src":
			item.FilePath = value
			if !filepath.IsAbs(value) {
				item.FilePath = filepath.Join(dir, value)
			}
		default:
			return fmt.Errorf("unsupported Docker secret source")
		}
		sources = append(sources, item)
	}
	store, err := secretsprovider.NewStore(sources)
	if err != nil {
		return err
	}
	opts.Session = append(opts.Session, secretsprovider.NewSecretProvider(store))
	return nil
}

func buildExport(opts *client.SolveOpt, tag, output string) error {
	const local = "type=local,dest="
	switch {
	case output == "type=cacheonly":
		return nil
	case strings.HasPrefix(output, local) && len(output) > len(local):
		opts.Exports = []client.ExportEntry{{Type: client.ExporterLocal, OutputDir: strings.TrimPrefix(output, local)}}
	case output == "" && tag != "":
		opts.Exports = []client.ExportEntry{{Type: "moby", Attrs: map[string]string{"name": tag}}}
	default:
		return fmt.Errorf("unsupported Docker build export")
	}
	return nil
}

func supportedBuildMode(args []string, progress string, provenance bool) bool {
	return len(args) == 1 && args[0] == "." && progress == "plain" && !provenance
}
