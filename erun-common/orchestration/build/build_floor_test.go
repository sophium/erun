package build

import (
	"runtime"
	"testing"
	"time"

	"github.com/sophium/erun/erun-common/base/core"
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
		separate              bool
		policy                diskheadroom.DiskHeadroomPolicy
	}{
		{"shared", "echo OrbStack", "", 140 * gib, 34 * gib, 140*gib/100*15 + 20*gib, true, buildDiskHeadroomPolicy},
		{"parallel", "echo OrbStack", "", 140 * gib, 56 * gib, 0, false, buildDiskHeadroomPolicy},
		{"enough", "echo OrbStack", "", 140 * gib, 45 * gib, 0, true, buildDiskHeadroomPolicy},
		{"small", "echo OrbStack", "", 75 * gib, 22 * gib, 25 * gib, true, buildDiskHeadroomPolicy},
		{"tiny", "echo OrbStack", "", 48 * gib, 22 * gib, 0, true, buildDiskHeadroomPolicy},
		{"unknown", "echo OrbStack", "", 0, 21 * gib, 0, false, buildDiskHeadroomPolicy},
		{"override", "echo OrbStack", "0", 140 * gib, 1 * gib, 0, false, buildDiskHeadroomPolicy},
		{"other", "echo Linux", "", 140 * gib, 34 * gib, 0, false, buildDiskHeadroomPolicy},
		{"failed", "exit 1", "", 140 * gib, 34 * gib, 0, false, buildDiskHeadroomPolicy},
		{"release", "echo OrbStack", "", 140 * gib, 34 * gib, 0, false, diskheadroom.ReleaseDiskHeadroomPolicy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(diskheadroom.ReleaseMinDiskHeadroomEnv, tc.override)
			t.Setenv("ERUN_DOCKER_BIN", writeExecutableScript(t, tc.probe))
			var got uint64
			separate := false
			policy := tc.policy
			policy.SeparatePackageChecks = func() { separate = true }
			read := func(diskheadroom.DiskHeadroomTimeouts) (diskheadroom.DiskHeadroomMeasurement, error) {
				return diskheadroom.DiskHeadroomMeasurement{Total: tc.total, Free: tc.free + got}, nil
			}
			reclaim := func(time.Duration) (uint64, error) { return 0, nil }
			prune := func(target uint64, _ time.Duration) error { got = target; return nil }
			if err := diskheadroom.EnsureDiskHeadroomWith(core.Context{}, policy, read, reclaim, reclaim, prune); err != nil {
				t.Fatal(err)
			}
			if separate != tc.separate {
				t.Fatalf("separate package checks = %t, want %t", separate, tc.separate)
			}
			if got != tc.want {
				t.Fatalf("prune target %d, want %d", got, tc.want)
			}
		})
	}
}
