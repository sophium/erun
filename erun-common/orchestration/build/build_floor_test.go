package build

import (
	"runtime"
	"testing"
	"time"

	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/primitive/shared/diskheadroom"
)

func TestBuildReservesSpaceBeforeOrbStackImageGC(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Docker df probes require a POSIX host")
	}
	const gib uint64 = 1 << 30
	for _, tc := range []struct {
		name, probe, override string
		total, free, want     uint64
		policy                diskheadroom.DiskHeadroomPolicy
	}{
		{"shared", "echo OrbStack", "", 140 * gib, 34 * gib, 140*gib/100*15 + 20*gib, buildDiskHeadroomPolicy},
		{"warm", "echo OrbStack", "", 140 * gib, 45 * gib, 0, buildDiskPolicy([]model.LinuxPackageSpec{{Reuse: true, Fingerprint: "cached"}})},
		{"cold", "echo OrbStack", "", 140 * gib, 45 * gib, 140*gib/100*15 + 32*gib, buildDiskPolicy([]model.LinuxPackageSpec{{Reuse: true, Fingerprint: "cached"}, {}})},
		{"no fingerprint", "echo OrbStack", "", 140 * gib, 45 * gib, 140*gib/100*15 + 32*gib, buildDiskPolicy([]model.LinuxPackageSpec{{Reuse: true}})},
		{"small", "echo OrbStack", "", 75 * gib, 22 * gib, 30 * gib, buildDiskHeadroomPolicy},
		{"unknown", "echo OrbStack", "", 0, 21 * gib, 0, buildDiskHeadroomPolicy},
		{"override", "echo OrbStack", "0", 140 * gib, 1 * gib, 0, buildDiskHeadroomPolicy},
		{"other", "echo Linux", "", 140 * gib, 34 * gib, 0, buildDiskHeadroomPolicy},
		{"failed", "exit 1", "", 140 * gib, 34 * gib, 0, buildDiskHeadroomPolicy},
		{"release", "echo OrbStack", "", 140 * gib, 34 * gib, 0, diskheadroom.ReleaseDiskHeadroomPolicy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(diskheadroom.ReleaseMinDiskHeadroomEnv, tc.override)
			t.Setenv("ERUN_DOCKER_BIN", writeExecutableScript(t, tc.probe))
			var got uint64
			read := func(diskheadroom.DiskHeadroomTimeouts) (diskheadroom.DiskHeadroomMeasurement, error) {
				return diskheadroom.DiskHeadroomMeasurement{Total: tc.total, Free: tc.free + got}, nil
			}
			reclaim := func(time.Duration) (uint64, error) { return 0, nil }
			prune := func(target uint64, _ time.Duration) error { got = target; return nil }
			if err := diskheadroom.EnsureDiskHeadroomWith(core.Context{}, tc.policy, read, reclaim, reclaim, prune); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("prune target %d, want %d", got, tc.want)
			}
		})
	}
}
