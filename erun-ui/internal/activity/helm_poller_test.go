package activity

import (
	"testing"
	"time"

	"github.com/sophium/erun/erun-common/base/config"
)

// At deploy start the prior release still reads "deployed" with the old version.
func TestApplyHelmReleaseSnapshotIgnoresStaleVersionOnDeployed(t *testing.T) {
	app := newHarness(Deps{})
	app.queue.start(Entry{
		Command:     "deploy",
		Tenant:      "erun",
		Environment: "local",
		Version:     "1.0.51-snapshot-20260510135933",
		Release:     "erun-devops",
		Namespace:   "erun-local",
		Source:      "trace",
	})

	app.applyHelmReleaseSnapshot("orbstack", helmReleaseSnapshot{
		Name:       "erun-devops",
		Namespace:  "erun-local",
		Status:     "deployed",
		AppVersion: "1.0.50-snapshot-prior",
		Updated:    helmUpdatedNow(t),
	})

	entry, ok := app.queue.findActive("erun", "local")
	if !ok {
		t.Fatal("entry must remain active when helm reports a different AppVersion as deployed")
	}
	if entry.Status != StatusRunning {
		t.Fatalf("entry status = %q, want running", entry.Status)
	}
}

// Same-version redeploys need the Updated freshness check.
func TestApplyHelmReleaseSnapshotIgnoresStaleTimestampOnDeployed(t *testing.T) {
	app := newHarness(Deps{})
	now := time.Now()
	app.queue.now = func() time.Time { return now }
	app.queue.start(Entry{
		Command:     "deploy",
		Tenant:      "erun",
		Environment: "local",
		Version:     "1.0.51-snapshot-20260510135933",
		Release:     "erun-devops",
		Namespace:   "erun-local",
		Source:      "trace",
	})

	staleUpdated := now.Add(-(helmDeployedFreshnessSkew + 5*time.Minute))
	app.applyHelmReleaseSnapshot("orbstack", helmReleaseSnapshot{
		Name:       "erun-devops",
		Namespace:  "erun-local",
		Status:     "deployed",
		AppVersion: "1.0.51-snapshot-20260510135933",
		Updated:    staleUpdated.Format("2006-01-02 15:04:05.999999999 -0700 MST"),
	})

	entry, ok := app.queue.findActive("erun", "local")
	if !ok {
		t.Fatal("entry must remain active when helm 'deployed' Updated predates entry.StartedAt")
	}
	if entry.Status != StatusRunning {
		t.Fatalf("entry status = %q, want running", entry.Status)
	}
}

func TestApplyHelmReleaseSnapshotFinalizesOnFreshDeployedMatch(t *testing.T) {
	app := newHarness(Deps{})
	app.queue.start(Entry{
		Command:     "deploy",
		Tenant:      "erun",
		Environment: "local",
		Version:     "1.0.51-snapshot-20260510135933",
		Release:     "erun-devops",
		Namespace:   "erun-local",
		Source:      "trace",
	})

	app.applyHelmReleaseSnapshot("orbstack", helmReleaseSnapshot{
		Name:       "erun-devops",
		Namespace:  "erun-local",
		Status:     "deployed",
		AppVersion: "1.0.51-snapshot-20260510135933",
		Updated:    helmUpdatedNow(t),
	})

	if _, stillActive := app.queue.findActive("erun", "local"); stillActive {
		t.Fatal("entry should be finalized when version matches and Updated is fresh")
	}
	history := app.queue.list()
	if len(history) != 1 || history[0].Status != StatusSucceeded {
		t.Fatalf("expected one succeeded entry in history, got %+v", history)
	}
}

// The version gate applies only to "deployed".
func TestApplyHelmReleaseSnapshotFinalizesOnFailedRegardlessOfVersion(t *testing.T) {
	app := newHarness(Deps{})
	app.queue.start(Entry{
		Command:     "deploy",
		Tenant:      "erun",
		Environment: "local",
		Version:     "1.0.51-snapshot-20260510135933",
		Release:     "erun-devops",
		Namespace:   "erun-local",
		Source:      "trace",
	})

	app.applyHelmReleaseSnapshot("orbstack", helmReleaseSnapshot{
		Name:       "erun-devops",
		Namespace:  "erun-local",
		Status:     "failed",
		AppVersion: "1.0.50-snapshot-prior",
	})

	if _, stillActive := app.queue.findActive("erun", "local"); stillActive {
		t.Fatal("entry should be finalized when helm reports failed")
	}
	history := app.queue.list()
	if len(history) != 1 || history[0].Status != StatusFailed {
		t.Fatalf("expected one failed entry in history, got %+v", history)
	}
}

func TestParseHelmUpdatedAcceptsHelmFormats(t *testing.T) {
	cases := []string{
		"2026-05-10 17:00:26.926452 +0300 EEST",
		"2026-05-10 17:00:26 +0300 EEST",
		"2026-05-10 17:00:26.926452 +0300",
		"2026-05-10T17:00:26.926452+03:00",
		"2026-05-10T17:00:26+03:00",
	}
	for _, value := range cases {
		if _, ok := parseHelmUpdated(value); !ok {
			t.Errorf("parseHelmUpdated rejected %q", value)
		}
	}
	if _, ok := parseHelmUpdated(""); ok {
		t.Error("parseHelmUpdated must reject empty input")
	}
	if _, ok := parseHelmUpdated("not a timestamp"); ok {
		t.Error("parseHelmUpdated must reject garbage input")
	}
}

// helm v4 removed `--all`; using it makes every poll fail silently.
func TestHelmListArgsAvoidsDeprecatedAllFlag(t *testing.T) {
	args := helmListTenantDevopsArgs("erun")
	for _, a := range args {
		if a == "--all" {
			t.Fatalf("--all is deprecated in helm v4; args = %v", args)
		}
	}
	for _, want := range []string{"--deployed", "--pending", "--failed", "--uninstalling"} {
		if !containsString(args, want) {
			t.Errorf("missing %s in helm list args: %v", want, args)
		}
	}
	if !containsPair(args, "--kube-context", "erun") {
		t.Errorf("expected --kube-context erun in args: %v", args)
	}
	bare := helmListTenantDevopsArgs("")
	if containsString(bare, "--kube-context") {
		t.Errorf("empty kube context should not append --kube-context; args = %v", bare)
	}
}

func containsString(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func containsPair(args []string, flag, value string) bool {
	for i := 0; i < len(args)-1; i++ {
		if args[i] == flag && args[i+1] == value {
			return true
		}
	}
	return false
}

func helmUpdatedNow(t *testing.T) string {
	t.Helper()
	return time.Now().Format("2006-01-02 15:04:05.999999999 -0700 MST")
}

func TestHelmRevisionCompletesAfterCustomPinChanges(t *testing.T) {
	envs := map[string]config.EnvConfig{
		"petios/develop": {Name: "develop", RuntimeChart: "custom", RuntimeVersion: "1.0.310"},
	}
	app := newTestService(Deps{Store: fakeStore{envs: envs}})
	release := helmReleaseSnapshot{Name: "petios-devops", Namespace: "petios-develop", Revision: "92", AppVersion: "1.0.311", Status: "pending-upgrade", Updated: time.Now().Add(-5 * time.Minute).Format(time.RFC3339)}
	app.applyHelmReleaseSnapshot("cloud", release)
	env := envs["petios/develop"]
	env.RuntimeVersion = "1.0.311"
	envs["petios/develop"] = env
	release.Status = "deployed"
	app.applyHelmReleaseSnapshot("other", release)
	release.Revision = "91"
	app.applyHelmReleaseSnapshot("cloud", release)
	if _, ok := app.queue.findActive("petios", "develop"); !ok {
		t.Fatal("unrelated release completed the upgrade")
	}
	release.Revision = "92"
	app.applyHelmReleaseSnapshot("cloud", release)
	if got := app.queue.list(); len(got) != 1 || got[0].Status != StatusSucceeded || got[0].Version != env.RuntimeVersion {
		t.Fatalf("expected completed upgrade with new pin, got %+v", got)
	}
}

func TestHelmLaterRevisionReplacesMissedCompletion(t *testing.T) {
	app := newTestService(Deps{})
	r := helmReleaseSnapshot{Name: "petios-devops", Namespace: "petios-review", AppVersion: "1.0.311", Revision: "99", Status: "pending-upgrade"}
	app.applyHelmReleaseSnapshot("cloud", r)
	r.Revision = "100"
	app.applyHelmReleaseSnapshot("cloud", r)
	got := app.queue.list()
	if len(got) != 2 || got[0].ID == got[1].ID || got[0].Status != StatusRunning || got[1].Status != StatusSkipped {
		t.Fatalf("expected a new pending revision and a superseded entry, got %+v", got)
	}
	r.Status = "failed"
	app.applyHelmReleaseSnapshot("cloud", r)
	if _, ok := app.queue.findActive("petios", "review"); ok {
		t.Fatal("failed upgrade still running")
	}
}
