package diskheadroom

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/sophium/erun/erun-common/base/core"
)

// ResolveMinDiskHeadroomBytes takes the larger of the absolute and proportional floors;
// the env override replaces both.
func ResolveMinDiskHeadroomBytes(total uint64) uint64 {
	if value, ok := diskFloorOverride(); ok {
		return value
	}
	return defaultDiskFloor(total)
}

func diskFloorOverride() (uint64, bool) {
	if raw := strings.TrimSpace(os.Getenv(ReleaseMinDiskHeadroomEnv)); raw != "" {
		if value, err := strconv.ParseUint(raw, 10, 64); err == nil {
			return value, true
		}
	}
	return 0, false
}

func defaultDiskFloor(total uint64) uint64 {
	floor := ReleaseMinDiskHeadroomBytes
	// Divide first: total*percent can overflow.
	if proportional := total / 100 * MinDiskHeadroomPercent; proportional > floor {
		floor = proportional
	}
	return floor
}

// OrbStack shares Docker images with its optional kubelet. With the default
// 85% image GC threshold, leave 15% free plus room for this build. Cap the
// extra policy at 40% of the disk so small daemons keep a working set.
func (policy DiskHeadroomPolicy) imageGCFloor(total uint64) uint64 {
	capBytes := total / 5 * 2
	return max(defaultDiskFloor(total), min(capBytes, total/100*15+min(capBytes, policy.ImageGCBuildGrowth)))
}

func (policy DiskHeadroomPolicy) diskFloor(ctx core.Context, total uint64) uint64 {
	if value, ok := diskFloorOverride(); ok {
		return value
	}
	floor := defaultDiskFloor(total)
	if policy.ImageGCBuildGrowth == 0 || policy.imageGCFloor(total) == floor {
		return floor
	}
	const format = "{{.OperatingSystem}}"
	policy.Limits.traceDisk("docker", "info", "-f", format)
	out, err := diskHeadroomOutput(policy.Limits.Read, "docker", "info", "-f", format)
	if err != nil || !strings.EqualFold(strings.TrimSpace(string(out)), "OrbStack") {
		return floor
	}
	target := policy.imageGCFloor(total)
	ctx.Trace(fmt.Sprintf("%s: reserving %s on OrbStack for build growth and Kubernetes image garbage collection (assumed threshold 85%%)", policy.Label, FormatGiB(target)))
	return target
}
