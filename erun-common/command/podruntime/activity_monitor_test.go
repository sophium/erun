package podruntime

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/adrg/xdg"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/infra/activity/idlestop"
	"github.com/sophium/erun/erun-common/infra/activity/sampling"
)

func isolateMonitor(t *testing.T) {
	t.Helper()
	old, oldConfig := xdg.CacheHome, xdg.ConfigHome
	xdg.ConfigHome = t.TempDir()
	xdg.CacheHome = t.TempDir()
	t.Cleanup(func() { xdg.CacheHome, xdg.ConfigHome = old, oldConfig })
	t.Setenv("PATH", t.TempDir())
}

func TestRuntimeMonitorSamplesWithoutCLI(t *testing.T) {
	isolateMonitor(t)
	t.Setenv("ERUN_TENANT", "demo")
	t.Setenv("ERUN_ENVIRONMENT", "test")
	t.Setenv("ERUN_CLOUD_ENVIRONMENT", "")
	t.Setenv("ERUN_CLOUD_INSTANCE_ID", "")
	boot := newRuntimeBoot(RuntimeEntrypointParams{HomeDir: t.TempDir(), ERunPath: "missing-erun"})
	boot.procRoot = t.TempDir()
	ctx := core.StderrOnlyContext()
	supervisor := newRuntimeSupervisor(ctx)
	if err := startRuntimeEnvironmentMonitor(ctx, boot, supervisor); err != nil {
		t.Fatal(err)
	}
	defer func() { close(supervisor.done); supervisor.loops.Wait() }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		sample, err := sampling.LoadResidentActivitySample("demo", "test")
		if err != nil {
			t.Fatal(err)
		}
		if !sample.SampledAt.IsZero() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("monitor did not persist initial sample")
		}
		time.Sleep(10 * time.Millisecond)
	}
	dir := boot.path(".erun", "demo", "test")
	stop := filepath.Join(dir, "idle-stop.log")
	if runtimeIdleStopTick(ctx, boot, supervisor, filepath.Join(dir, "idle-monitor.log"), stop) {
		t.Fatal("missing config authorized a stop")
	}
	if info, err := os.Stat(stop); err != nil || info.Size() != 0 {
		t.Fatal("attempted stop without a decision")
	}
}

func TestMonitorFireRetainsArmedState(t *testing.T) {
	isolateMonitor(t)
	var buf bytes.Buffer
	status := model.EnvironmentIdleStatus{ManagedCloud: true, StopEligible: true, GracePeriodSeconds: 60}
	armed, err := CheckActivityStop(status, "demo", "test", "example", &buf)
	if err == nil || armed.Since.IsZero() {
		t.Fatalf("expected grace window, got %+v %v", armed, err)
	}
	armed.Since = time.Now().UTC().Add(-time.Duration(armed.GraceSeconds+1) * time.Second)
	if err := idlestop.SaveEnvironmentStopPending("demo", "test", armed); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	state, err := CheckActivityStop(status, "demo", "test", "", &buf)
	if err != nil {
		t.Fatal(err)
	}
	var decision model.StopReadyJSON
	if err := json.Unmarshal(buf.Bytes(), &decision); err != nil {
		t.Fatal(err)
	}
	if decision.Action != idlestop.IdleStopActionFire || decision.PendingState == nil || !decision.PendingState.Since.Equal(state.Since) || !state.Since.Equal(armed.Since) {
		t.Fatalf("lost armed state %s", buf.String())
	}
	assertPendingRemoved(t)
}

func assertPendingRemoved(t *testing.T) {
	t.Helper()
	if _, ok, err := idlestop.LoadEnvironmentStopPending("demo", "test"); ok || err != nil {
		t.Fatal("pending file survived fire", err)
	}
}
