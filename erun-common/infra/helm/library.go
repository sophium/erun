package helm

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/sophium/erun/erun-common/base/core"

	"github.com/sophium/erun/erun-common/base/kubeauth"
	"helm.sh/helm/v4/pkg/action"
	"helm.sh/helm/v4/pkg/cli"
	"helm.sh/helm/v4/pkg/downloader"
	"helm.sh/helm/v4/pkg/getter"
	"helm.sh/helm/v4/pkg/kube"
	"helm.sh/helm/v4/pkg/registry"
)

func Rollback(contextName, namespace, name, timeout string, out io.Writer) error {
	settings := cli.New()
	if contextName != "" {
		settings.KubeContext = contextName
	}
	if namespace != "" {
		settings.SetNamespace(namespace)
	}
	if out == nil {
		out = io.Discard
	}
	cfg := action.NewConfiguration(action.ConfigurationSetLogger(slog.NewTextHandler(out, nil)))
	if err := cfg.Init(kubeauth.DesktopGetter(settings.RESTClientGetter()), settings.Namespace(), os.Getenv("HELM_DRIVER")); err != nil {
		return err
	}
	d, err := time.ParseDuration(timeout)
	if err != nil {
		return err
	}
	r := action.NewRollback(cfg)
	r.Timeout = d
	r.WaitStrategy = kube.StatusWatcherStrategy
	return r.Run(name)
}

func chartOperation(spec CommandSpec, w io.Writer) error {
	if w == nil {
		w = io.Discard
	}
	if spec.Name == "helm" && core.HasBinaryOverride("helm") {
		return chartCommand(spec, w)
	}
	a := spec.Args
	if len(a) < 2 || spec.Name != "helm" {
		return fmt.Errorf("invalid Helm operation")
	}
	settings := cli.New()
	client, err := registry.NewClient(registry.ClientOptWriter(w), registry.ClientOptCredentialsFile(settings.RegistryConfig))
	if err != nil {
		return err
	}
	return runChartAction(spec, w, settings, client)
}

func configurePull(p *action.Pull, a []string) error {
	for i := 2; i < len(a); i++ {
		if a[i] == "--untar" {
			p.Untar = true
			continue
		}
		if i+1 >= len(a) {
			return fmt.Errorf("missing chart option value")
		}
		switch a[i] {
		case "--version":
			p.Version = a[i+1]
		case "--destination":
			p.DestDir = a[i+1]
		case "--untardir":
			p.UntarDir = a[i+1]
		default:
			return fmt.Errorf("unknown pull option %s", a[i])
		}
		i++
	}
	return nil
}

func chartDependencies(a []string, w io.Writer, settings *cli.EnvSettings, client *registry.Client) error {
	if len(a) != 3 {
		return fmt.Errorf("missing chart path")
	}
	m := downloader.Manager{Out: w, ChartPath: a[2], Getters: getter.All(settings), RegistryClient: client, RepositoryConfig: settings.RepositoryConfig, RepositoryCache: settings.RepositoryCache}
	if a[1] == "update" {
		return m.Update()
	}
	if a[1] == "build" {
		return m.Build()
	}
	return fmt.Errorf("unknown Helm dependency operation")
}

func chartCommand(spec CommandSpec, w io.Writer) error {
	cmd := core.Command("helm", spec.Args...)
	cmd.Dir = spec.Dir
	cmd.Stdout = w
	cmd.Stderr = w
	return cmd.Run()
}

func runChartAction(spec CommandSpec, w io.Writer, settings *cli.EnvSettings, client *registry.Client) error {
	a := spec.Args
	var err error
	cfg := action.NewConfiguration()
	cfg.RegistryClient = client
	var msg string
	switch a[0] {
	case "dependency":
		return chartDependencies(a, w, settings, client)
	case "package":
		if len(a) != 6 {
			return fmt.Errorf("invalid chart package arguments")
		}
		p := action.NewPackage()
		p.Version = a[3]
		p.AppVersion = a[5]
		p.Destination = spec.Dir
		msg, err = p.Run(filepath.Join(spec.Dir, a[1]), nil)
	case "push":
		if len(a) != 3 {
			return fmt.Errorf("missing chart destination")
		}
		p := action.NewPushWithOpts(action.WithPushConfig(cfg), action.WithPushOptWriter(w))
		p.Settings = settings
		msg, err = p.Run(filepath.Join(spec.Dir, a[1]), a[2])
	case "pull":
		p := action.NewPull(action.WithConfig(cfg))
		p.Settings = settings
		if err := configurePull(p, a); err != nil {
			return err
		}
		msg, err = p.Run(a[1])
	default:
		return fmt.Errorf("unsupported chart operation %s", a[0])
	}
	if msg != "" {
		_, _ = fmt.Fprintln(w, msg)
	}
	return err
}
