package build

import (
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/primitive/shared/diskheadroom"
)

var buildDiskHeadroomPolicy = diskheadroom.DiskHeadroomPolicy{Label: "build", CheckImageGC: true, Refuse: false, Limits: diskheadroom.DiskHeadroomDefaultTimeouts}

// EnsureBuildDiskHeadroom is the build preflight; it warns instead of refusing.
func EnsureBuildDiskHeadroom(ctx *core.Context) error {
	policy := buildDiskHeadroomPolicy
	policy.SeparatePackageChecks = func() { ctx.SeparatePackageChecks = true }
	diskheadroom.EnsureBuildCacheRetention(*ctx, policy)
	return diskheadroom.EnsureDiskHeadroomWith(*ctx, policy, diskheadroom.DockerRootDiskBytes, diskheadroom.DockerReclaimableBytes, diskheadroom.DockerBuildCacheReclaimable, diskheadroom.RunDiskHeadroomPrune)
}
