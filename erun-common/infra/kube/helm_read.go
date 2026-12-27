package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"time"

	"github.com/sophium/erun/erun-common/base/core"
	ri "helm.sh/helm/v4/pkg/release"
	release "helm.sh/helm/v4/pkg/release/v1"
	"helm.sh/helm/v4/pkg/storage/driver"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	typed "k8s.io/client-go/kubernetes/typed/core/v1"
)

// Helm's storage drivers use context.Background for List and Query.
type releaseSecrets struct {
	typed.SecretInterface
	ctx context.Context
}

func (s releaseSecrets) List(_ context.Context, opts metav1.ListOptions) (*v1.SecretList, error) {
	return s.SecretInterface.List(s.ctx, opts)
}

type releaseMaps struct {
	typed.ConfigMapInterface
	ctx context.Context
}

func (s releaseMaps) List(_ context.Context, opts metav1.ListOptions) (*v1.ConfigMapList, error) {
	return s.ConfigMapInterface.List(s.ctx, opts)
}

type releaseRow struct {
	Name       string `json:"name"`
	Namespace  string `json:"namespace"`
	Revision   string `json:"revision"`
	Updated    string `json:"updated"`
	Status     string `json:"status"`
	Chart      string `json:"chart"`
	AppVersion string `json:"app_version"`
}

// ReadHelm handles the release queries emitted by observe, doctor and the desktop.
func ReadHelm(parent context.Context, args []string) ([]byte, error) {
	if core.HasBinaryOverride("helm") {
		return core.CommandContext(parent, "helm", args...).Output()
	}
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	if len(args) < 2 {
		return nil, fmt.Errorf("missing Helm arguments")
	}
	opts, err := parseHelmRead(args)
	if err != nil {
		return nil, err
	}
	contextName, ns, all, filter, output, statuses := opts.contextName, opts.ns, opts.all, opts.filter, opts.output, opts.statuses
	if ns == "" && !all {
		var err error
		ns, err = KubernetesContextNamespace(contextName)
		if err != nil {
			return nil, err
		}
	}
	d, err := helmReadDriver(ctx, contextName, ns)
	if err != nil {
		return nil, err
	}
	if args[0] == "list" {
		return listHelmReleases(d, filter, statuses)
	}
	return readNamedRelease(d, args, output)
}

func renderHelmRelease(r *release.Release, args []string, output string) ([]byte, error) {
	switch args[0] {
	case "status":
		if output == "json" {
			return json.Marshal(map[string]any{"name": r.Name, "namespace": r.Namespace, "version": r.Version, "info": r.Info, "config": r.Config})
		}
		return []byte(fmt.Sprintf("NAME: %s\nNAMESPACE: %s\nSTATUS: %s\nREVISION: %d", r.Name, r.Namespace, r.Info.Status, r.Version)), nil
	case "get":
		if args[1] == "values" {
			return json.Marshal(r.Config)
		}
		if args[1] == "metadata" && r.Chart != nil && r.Chart.Metadata != nil {
			return json.Marshal(r.Chart.Metadata)
		}
	}
	return nil, fmt.Errorf("unsupported Helm query")
}

func readNamedRelease(d driver.Driver, args []string, output string) ([]byte, error) {
	name := args[1]
	if args[0] == "get" && len(args) > 2 {
		name = args[2]
	}
	history, err := d.Query(map[string]string{"owner": "helm", "name": name})
	if err != nil {
		return nil, err
	}
	if len(history) == 0 {
		return nil, driver.ErrReleaseNotFound
	}
	return renderLatest(history, args, output)
}

func renderLatest(history []ri.Releaser, args []string, output string) ([]byte, error) {
	var r *release.Release
	for _, raw := range history {
		candidate, ok := raw.(*release.Release)
		if !ok || candidate == nil {
			return nil, fmt.Errorf("unexpected Helm release type %T", raw)
		}
		if r == nil || candidate.Version > r.Version {
			r = candidate
		}
	}
	if r.Info == nil {
		return nil, fmt.Errorf("missing Helm release info")
	}
	return renderHelmRelease(r, args, output)
}

func helmReleaseRows(latest map[string]*release.Release, statuses map[string]bool) ([]byte, error) {
	rows := make([]releaseRow, 0, len(latest))
	for _, r := range latest {
		if r.Info == nil || r.Chart == nil || r.Chart.Metadata == nil {
			return nil, fmt.Errorf("incomplete Helm release %s", r.Name)
		}
		status := r.Info.Status.String()
		if len(statuses) > 0 && !statuses[status] && (!statuses["pending"] || !r.Info.Status.IsPending()) {
			continue
		}
		m := r.Chart.Metadata
		rows = append(rows, releaseRow{r.Name, r.Namespace, strconv.Itoa(r.Version), r.Info.LastDeployed.Format(time.RFC3339Nano), status, m.Name + "-" + m.Version, m.AppVersion})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Name == rows[j].Name {
			return rows[i].Namespace < rows[j].Namespace
		}
		return rows[i].Name < rows[j].Name
	})
	return json.Marshal(rows)
}

func listHelmReleases(d driver.Driver, filter string, statuses map[string]bool) ([]byte, error) {
	re, err := regexp.Compile(filter)
	if err != nil {
		return nil, err
	}
	releases, err := d.List(func(ri.Releaser) bool { return true })
	if err != nil {
		return nil, err
	}
	latest := map[string]*release.Release{}
	for _, raw := range releases {
		r, ok := raw.(*release.Release)
		if !ok || r == nil {
			return nil, fmt.Errorf("unexpected Helm release type %T", raw)
		}
		if !re.MatchString(r.Name) {
			continue
		}
		k := r.Namespace + "/" + r.Name
		if latest[k] == nil || latest[k].Version < r.Version {
			latest[k] = r
		}
	}
	return helmReleaseRows(latest, statuses)
}

func helmReadDriver(ctx context.Context, contextName, ns string) (driver.Driver, error) {
	c, err := KubernetesClientsetForContext(contextName)
	if err != nil {
		return nil, err
	}
	var d driver.Driver
	switch os.Getenv("HELM_DRIVER") {
	case "", "secrets", "secret":
		d = driver.NewSecrets(releaseSecrets{c.CoreV1().Secrets(ns), ctx})
	case "configmaps", "configmap":
		d = driver.NewConfigMaps(releaseMaps{c.CoreV1().ConfigMaps(ns), ctx})
	default:
		return nil, fmt.Errorf("unsupported Helm storage driver %q", os.Getenv("HELM_DRIVER"))
	}
	return d, nil
}

func parseHelmRead(args []string) (*helmReadOptions, error) {
	var contextName, ns, filter, output string
	all := false
	statuses := map[string]bool{}
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--all-namespaces":
			all = true
		case "--deployed", "--failed", "--pending", "--uninstalling":
			statuses[args[i][2:]] = true
		case "--namespace", "-n", "--kube-context", "--filter", "-o", "--output":
			flag := args[i]
			i++
			if i >= len(args) {
				return nil, fmt.Errorf("missing value for %s", flag)
			}
			setHelmOption(flag, args[i], &ns, &contextName, &filter, &output)

		}
	}
	return &helmReadOptions{contextName, ns, filter, output, all, statuses}, nil
}

type helmReadOptions struct {
	contextName, ns, filter, output string
	all                             bool
	statuses                        map[string]bool
}

func setHelmOption(flag, value string, ns, contextName, filter, output *string) {
	switch flag {
	case "--namespace", "-n":
		*ns = value
	case "--kube-context":
		*contextName = value
	case "--filter":
		*filter = value
	default:
		*output = value
	}
}
