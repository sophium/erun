package activity

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/sophium/erun/erun-common/infra/kube"
	"github.com/sophium/erun/erun-ui/internal/commandtrace"

	"github.com/sophium/erun/erun-common/base/config"
)

type helmReleaseSnapshot struct {
	Name       string `json:"name"`
	Namespace  string `json:"namespace"`
	Revision   string `json:"revision"`
	Status     string `json:"status"`
	Chart      string `json:"chart"`
	AppVersion string `json:"app_version"`
	Updated    string `json:"updated"`
}

func (s *Service) runHelmReleasePoller(stop <-chan struct{}) {
	ticker := time.NewTicker(activityPollerInterval)
	defer ticker.Stop()
	s.reconcileHelmReleasesOnce()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			s.reconcileHelmReleasesOnce()
		}
	}
}

// One context's errors are swallowed so it cannot stall the rest.
func (s *Service) reconcileHelmReleasesOnce() {
	contexts := s.watchedKubeContexts()
	if len(contexts) == 0 {
		return
	}
	ctx := s.d.Context()
	for _, kubeContext := range contexts {
		releases, err := listTenantDevopsHelmReleases(ctx, kubeContext)
		if err != nil {
			continue
		}
		seen := make(map[string]struct{}, len(releases))
		for _, release := range releases {
			s.applyHelmReleaseSnapshot(kubeContext, release)
			seen[helmReleaseKey(release.Namespace, release.Name)] = struct{}{}
		}
		s.finalizeMissingHelmReleasesForContext(kubeContext, seen)
	}
}

// Explicit status flags, not `--all`, which helm v4 dropped; a failing list
// leaves deploy entries stuck running.
func helmListTenantDevopsArgs(kubeContext string) []string {
	args := []string{
		"list",
		"--all-namespaces",
		"--deployed",
		"--pending",
		"--failed",
		"--uninstalling",
		"--output", "json",
		"--filter", "-devops$",
	}
	if strings.TrimSpace(kubeContext) != "" {
		args = append(args, "--kube-context", kubeContext)
	}
	return args
}

func listTenantDevopsHelmReleases(ctx context.Context, kubeContext string) ([]helmReleaseSnapshot, error) {
	args := helmListTenantDevopsArgs(kubeContext)
	commandtrace.Command("helm", args...)
	out, err := kube.ReadHelm(ctx, args)
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(out))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	var releases []helmReleaseSnapshot
	if err := json.Unmarshal([]byte(trimmed), &releases); err != nil {
		return nil, err
	}
	return releases, nil
}

func (s *Service) applyHelmReleaseSnapshot(kubeContext string, release helmReleaseSnapshot) {
	tenant, environment, ok := splitTenantDevopsRelease(release.Name, release.Namespace)
	if !ok {
		return
	}
	// Helm assigns the revision before the CLI saves the new runtime pin.
	// Its updated time also predates discovery when an upgrade is already underway.
	revision, _ := strconv.ParseInt(release.Revision, 10, 64)
	active, tracking := s.queue.findActiveByCommand("deploy", tenant, environment)
	if active.helmRevision > 0 {
		if active.KubernetesContext != kubeContext || revision < active.helmRevision {
			return
		}
		if revision > active.helmRevision {
			s.finishHelmActivity(active, StatusSkipped, "superseded by a newer Helm revision", "")
			tracking = false
		}
	}
	if !tracking {
		switch normalizeHelmStatus(release.Status) {
		case "pending-install", "pending-upgrade", "pending-rollback", "uninstalling":
			s.upsertHelmActivity(tenant, environment, kubeContext, release, revision)
		}
		return
	}
	s.reconcileActiveHelmRelease(active, release)
}

func (s *Service) reconcileActiveHelmRelease(active Entry, release helmReleaseSnapshot) {
	switch normalizeHelmStatus(release.Status) {
	case "deployed":
		version := s.observedRuntimeVersion(active.Tenant, active.Environment, release)
		if active.helmRevision > 0 || helmDeployedSnapshotMatchesEntry(release, version, active) {
			s.finishHelmActivity(active, StatusSucceeded, "", version)
		}
	case "failed":
		s.finishHelmActivity(active, StatusFailed, "helm release failed", "")
	}
}

// Trace entries have no Helm revision, so require a fresh version match.
const helmDeployedFreshnessSkew = 60 * time.Second

// observedRuntimeVersion is the release's appVersion (the chart's), unless the
// env states its runtime chart separately, where the recorded runtime version wins.
func (s *Service) observedRuntimeVersion(tenant, environment string, release helmReleaseSnapshot) string {
	observed := strings.TrimSpace(release.AppVersion)
	env, ok := s.lookupEnvConfig(tenant, environment)
	if !ok || strings.TrimSpace(env.RuntimeChart) == "" {
		return observed
	}
	if recorded := strings.TrimSpace(env.RuntimeVersion); recorded != "" {
		return recorded
	}
	return observed
}

// lookupEnvConfig matches the environment name case-insensitively, as the sidebar lists it.
func (s *Service) lookupEnvConfig(tenant, environment string) (config.EnvConfig, bool) {
	tenant = strings.TrimSpace(tenant)
	environment = strings.TrimSpace(environment)
	if tenant == "" || environment == "" {
		return config.EnvConfig{}, false
	}
	envs, err := s.d.Store.ListEnvConfigs(tenant)
	if err != nil {
		return config.EnvConfig{}, false
	}
	for _, env := range envs {
		if strings.EqualFold(strings.TrimSpace(env.Name), environment) {
			return env, true
		}
	}
	return config.EnvConfig{}, false
}

func helmDeployedSnapshotMatchesEntry(release helmReleaseSnapshot, observed string, entry Entry) bool {
	expected := strings.TrimSpace(entry.Version)
	observed = strings.TrimSpace(observed)
	if expected == "" || observed == "" || expected != observed {
		return false
	}
	updated, ok := parseHelmUpdated(release.Updated)
	if !ok {
		return false
	}
	if updated.Add(helmDeployedFreshnessSkew).Before(entry.StartedAt) {
		return false
	}
	return true
}

// helmUpdatedLayouts are the timestamp shapes helm versions emit.
var helmUpdatedLayouts = []string{
	"2006-01-02 15:04:05.999999999 -0700 MST",
	"2006-01-02 15:04:05 -0700 MST",
	"2006-01-02 15:04:05.999999999 -0700",
	"2006-01-02 15:04:05 -0700",
	time.RFC3339Nano,
	time.RFC3339,
}

func parseHelmUpdated(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	for _, layout := range helmUpdatedLayouts {
		if t, err := time.Parse(layout, value); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// Give each observed revision its own identity, even on a same-version redeploy.
func (s *Service) upsertHelmActivity(tenant, environment, kubeContext string, release helmReleaseSnapshot, revision int64) {
	if _, ok := s.queue.findActiveByCommand("deploy", tenant, environment); ok {
		return
	}
	entry, fresh := s.queue.start(Entry{
		helmRevision:      revision,
		StartedAt:         s.queue.now().UTC(),
		Command:           "deploy",
		Tenant:            tenant,
		Environment:       environment,
		Version:           s.observedRuntimeVersion(tenant, environment, release),
		Release:           release.Name,
		Namespace:         release.Namespace,
		KubernetesContext: kubeContext,
		Source:            "helm",
		Summary:           "deploy " + tenant + "/" + environment,
	})
	if !fresh {
		return
	}
	s.lockTerminalsForActivity(entry)
	s.startStatusPoller(entry)
}

// Idempotent: other paths may finalize first.
func (s *Service) finishHelmActivity(active Entry, status Status, errMsg, version string) {
	if final, finished := s.queue.finishWithVersion(active.ID, status, errMsg, version); finished {
		s.unlockTerminalsForActivity(final)
	}
}

// finalizeMissingHelmReleasesForContext finalizes entries whose release was deleted mid-deploy.
func (s *Service) finalizeMissingHelmReleasesForContext(kubeContext string, seen map[string]struct{}) {
	for _, entry := range s.queue.list() {
		if entry.Status != StatusRunning {
			continue
		}
		if entry.Command != "deploy" || entry.Source != "helm" {
			continue
		}
		if entry.KubernetesContext != kubeContext {
			continue
		}
		if _, ok := seen[helmReleaseKey(entry.Namespace, entry.Release)]; ok {
			continue
		}
		// A fresh entry may race the next `helm list`.
		if time.Since(entry.StartedAt) < 2*activityPollerInterval {
			continue
		}
		if final, finished := s.queue.finish(entry.ID, StatusFailed, "helm release no longer exists"); finished {
			s.unlockTerminalsForActivity(final)
		}
	}
}

// A `<tenant>-devops` release lives in a `<tenant>-<env>` namespace.
func splitTenantDevopsRelease(release, namespace string) (string, string, bool) {
	release = strings.TrimSpace(release)
	namespace = strings.TrimSpace(namespace)
	if !strings.HasSuffix(release, "-devops") {
		return "", "", false
	}
	tenant := strings.TrimSuffix(release, "-devops")
	if tenant == "" {
		return "", "", false
	}
	prefix := tenant + "-"
	if !strings.HasPrefix(namespace, prefix) {
		return "", "", false
	}
	environment := strings.TrimPrefix(namespace, prefix)
	if environment == "" {
		return "", "", false
	}
	return tenant, environment, true
}

// normalizeHelmStatus also accepts older helm's underscore-separated names.
func normalizeHelmStatus(status string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(status)), "_", "-")
}

func helmReleaseKey(namespace, release string) string {
	return strings.TrimSpace(namespace) + "/" + strings.TrimSpace(release)
}
