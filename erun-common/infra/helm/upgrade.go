package helm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/sophium/erun/erun-common/base/kubeauth"
	"github.com/spf13/pflag"
	"helm.sh/helm/v4/pkg/action"
	"helm.sh/helm/v4/pkg/chart"
	"helm.sh/helm/v4/pkg/chart/loader"
	"helm.sh/helm/v4/pkg/cli"
	"helm.sh/helm/v4/pkg/cli/values"
	"helm.sh/helm/v4/pkg/getter"
	"helm.sh/helm/v4/pkg/kube"
	"helm.sh/helm/v4/pkg/registry"
	"helm.sh/helm/v4/pkg/release"
	"helm.sh/helm/v4/pkg/release/common"
	"helm.sh/helm/v4/pkg/storage/driver"
)

type upgradeOptions struct {
	name, path, version, namespace, context string
	timeout                                 time.Duration
	values                                  values.Options
	debug                                   bool
}

// Consume the same spec as the trace. Reject new flags until their SDK
// semantics are implemented so the preview cannot silently diverge.
func parseUpgrade(spec CommandSpec) (upgradeOptions, error) {
	var o upgradeOptions
	if spec.Name != "helm" || len(spec.Args) == 0 || spec.Args[0] != "upgrade" {
		return o, fmt.Errorf("expected Helm upgrade")
	}
	flags := pflag.NewFlagSet("upgrade", pflag.ContinueOnError)
	flags.SetOutput(io.Discard)
	install := flags.Bool("install", false, "")
	wait := flags.Bool("wait", false, "")
	jobs := flags.Bool("wait-for-jobs", false, "")
	force := flags.Bool("force-conflicts", false, "")
	server := flags.String("server-side", "", "")
	flags.BoolVar(&o.debug, "debug", false, "")
	flags.StringVar(&o.namespace, "namespace", "", "")
	flags.StringVar(&o.context, "kube-context", "", "")
	flags.StringVar(&o.version, "version", "", "")
	flags.DurationVar(&o.timeout, "timeout", 5*time.Minute, "")
	flags.StringArrayVarP(&o.values.ValueFiles, "values", "f", nil, "")
	flags.StringArrayVar(&o.values.Values, "set", nil, "")
	flags.StringArrayVar(&o.values.StringValues, "set-string", nil, "")
	flags.StringArrayVar(&o.values.JSONValues, "set-json", nil, "")
	if err := flags.Parse(spec.Args[1:]); err != nil {
		return o, err
	}
	if !validStrategy(*server, *install, *wait, *jobs, *force) {
		return o, fmt.Errorf("unexpected Helm upgrade strategy")
	}
	if flags.NArg() != 2 {
		return o, fmt.Errorf("expected release and chart")
	}
	o.name, o.path = flags.Arg(0), flags.Arg(1)
	return o, nil
}

// Upgrade implements the desktop's upgrade --install using Helm's action API.
func Upgrade(ctx context.Context, spec CommandSpec, out io.Writer) error {
	o, err := parseUpgrade(spec)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	settings := cli.New()
	if o.context != "" {
		settings.KubeContext = o.context
	}
	settings.SetNamespace(o.namespace)
	settings.Debug = o.debug
	cfg := action.NewConfiguration(action.ConfigurationSetLogger(slog.NewTextHandler(out, nil)))
	if err = cfg.Init(kubeauth.DesktopGetter(settings.RESTClientGetter()), settings.Namespace(), os.Getenv("HELM_DRIVER")); err != nil {
		return err
	}
	client, err := registry.NewClient(registry.ClientOptWriter(out), registry.ClientOptCredentialsFile(settings.RegistryConfig))
	if err != nil {
		return err
	}
	cfg.RegistryClient = client
	return o.run(ctx, cfg, settings)
}

func (o upgradeOptions) run(ctx context.Context, cfg *action.Configuration, settings *cli.EnvSettings) error {
	missing, replace, err := o.installState(cfg)
	if err != nil {
		return err
	}
	u := action.NewUpgrade(cfg)
	u.SetRegistryClient(cfg.RegistryClient)
	u.Version = o.version
	u.Namespace = settings.Namespace()
	u.Timeout = o.timeout
	u.WaitStrategy = kube.StatusWatcherStrategy
	u.WaitForJobs = true
	u.ServerSideApply = "true"
	u.ForceConflicts = true
	u.MaxHistory = 10
	path, err := u.LocateChart(o.path, settings)
	if err != nil {
		return err
	}
	vals, err := o.values.MergeValues(getter.All(settings))
	if err != nil {
		return err
	}
	ch, err := loader.Load(path)
	if err != nil {
		return err
	}
	meta, err := chart.NewAccessor(ch)
	if err != nil {
		return err
	}
	if err = action.CheckDependencies(ch, meta.MetaDependencies()); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if missing || replace {
		i := action.NewInstall(cfg)
		i.SetRegistryClient(cfg.RegistryClient)
		i.ReleaseName = o.name
		i.Replace = replace
		i.Namespace = u.Namespace
		i.Timeout = u.Timeout
		i.WaitStrategy = u.WaitStrategy
		i.WaitForJobs = u.WaitForJobs
		i.ServerSideApply = true
		i.ForceConflicts = u.ForceConflicts
		_, err = i.RunWithContext(ctx, ch, vals)
	} else {
		_, err = u.RunWithContext(ctx, o.name, ch, vals)
	}
	return err
}

func (o upgradeOptions) installState(cfg *action.Configuration) (bool, bool, error) {
	history := action.NewHistory(cfg)
	history.Max = 1
	list, err := history.Run(o.name)
	missing := errors.Is(err, driver.ErrReleaseNotFound)
	if err != nil && !missing {
		return false, false, err
	}
	replace := false
	if len(list) > 0 {
		last, e := release.NewAccessor(list[len(list)-1])
		if e != nil {
			return false, false, e
		}
		replace = last.Status() == string(common.StatusUninstalled)
	}
	return missing, replace, nil
}

func validStrategy(server string, install, wait, jobs, force bool) bool {
	return server == "true" && install && wait && jobs && force
}
