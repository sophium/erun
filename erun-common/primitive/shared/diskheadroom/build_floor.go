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
// 85% image GC threshold, leave 15% free plus 20 GiB for growth (an ARM64
// rebuild consumed over 15 GiB). Cap the extra policy at one third of the
// disk so a small daemon is still able to retain a working set.
func imageGCFloor(total uint64) uint64 {
	return max(defaultDiskFloor(total), min(total/3, total/100*15+ReleaseMinDiskHeadroomBytes))
}

func (policy DiskHeadroomPolicy) diskFloor(ctx core.Context, total uint64) uint64 {
	if value, ok := diskFloorOverride(); ok {
		return value
	}
	floor := defaultDiskFloor(total)
	if !policy.CheckImageGC || imageGCFloor(total) == floor {
		return floor
	}
	const format = "{{.OperatingSystem}}"
	policy.Limits.traceDisk("docker", "info", "-f", format)
	out, err := diskHeadroomOutput(policy.Limits.Read, "docker", "info", "-f", format)
	if err != nil || !strings.EqualFold(strings.TrimSpace(string(out)), "OrbStack") {
		return floor
	}
	target := imageGCFloor(total)
	ctx.Trace(fmt.Sprintf("%s: reserving %s on OrbStack for build growth and Kubernetes image garbage collection (assumed threshold 85%%)", policy.Label, FormatGiB(target)))
	return target
}
