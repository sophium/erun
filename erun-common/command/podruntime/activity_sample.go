package podruntime

import (
	"os"
	"time"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/config/runtimeresources"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/infra/activity/records"
	"github.com/sophium/erun/erun-common/infra/activity/sampling"
	"github.com/sophium/erun/erun-common/primitive/deploy/runtimeusage"
)

func recordActivityIf(found bool, tenant, environment, kind string) error {
	if !found {
		return nil
	}
	return records.RecordEnvironmentActivity(model.EnvironmentActivityParams{
		Tenant:      tenant,
		Environment: environment,
		Kind:        kind,
	})
}

// SampleActivity records resident CPU, cgroup and interactive SSH activity.
func SampleActivity(tenant, environment, procRoot, cgroupRoot string) (model.ResidentActivityResult, error) {
	previous, err := sampling.LoadResidentActivitySample(tenant, environment)
	if err != nil {
		return model.ResidentActivityResult{}, err
	}
	result, err := sampling.ScanResidentActivity(procRoot, os.Getpid(), previous, time.Now())
	if err != nil {
		return model.ResidentActivityResult{}, err
	}
	if err := sampling.SaveResidentActivitySample(tenant, environment, result.Sample); err != nil {
		return model.ResidentActivityResult{}, err
	}
	if err := retainRuntimeUsage(tenant, environment, cgroupRoot); err != nil {
		return model.ResidentActivityResult{}, err
	}
	if err := recordActivityIf(result.Busy, tenant, environment, records.ActivityKindProcess); err != nil {
		return model.ResidentActivityResult{}, err
	}
	interactiveSSH, err := sampling.ScanInteractiveSSHSession(procRoot)
	if err != nil {
		return model.ResidentActivityResult{}, err
	}
	if err := recordActivityIf(interactiveSSH, tenant, environment, config.ActivityKindSSH); err != nil {
		return model.ResidentActivityResult{}, err
	}
	return result, nil
}

// retainRuntimeUsage records nothing when the host supplies no cgroup counters.
func retainRuntimeUsage(tenant, environment, cgroupRoot string) error {
	sample := runtimeresources.ReadLocalRuntimeUsage(cgroupRoot)
	if !sample.HasCounters() {
		return nil
	}
	history, err := runtimeusage.LoadRuntimeUsageHistory(tenant, environment)
	if err != nil {
		return err
	}
	return SaveRuntimeUsageHistory(tenant, environment, AppendRuntimeUsageSample(history, sample, time.Now()))
}
