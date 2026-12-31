package build

import (
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/primitive/shared/diskheadroom"
)

var buildDiskHeadroomPolicy = diskheadroom.DiskHeadroomPolicy{Label: "build", ImageGCBuildGrowth: 20 << 30, Refuse: false, Limits: diskheadroom.DiskHeadroomDefaultTimeouts}

// ARM64 image rebuilds grew by over 15 GiB. With uncached package checks
// the same checkout crossed 24 GiB before image export. Keep the smaller
// allowance for repeats so a warm build need not prune for the cold peak.
func buildDiskPolicy(packages []model.LinuxPackageSpec) diskheadroom.DiskHeadroomPolicy {
	policy := buildDiskHeadroomPolicy
	for _, pkg := range packages {
		if !pkg.Reuse || pkg.Fingerprint == "" {
			policy.ImageGCBuildGrowth = 32 << 30
			break
		}
	}
	return policy
}

// EnsureBuildDiskHeadroom is the build preflight; it warns instead of refusing.
func EnsureBuildDiskHeadroom(ctx core.Context, packages []model.LinuxPackageSpec) error {
	policy := buildDiskPolicy(packages)
	diskheadroom.EnsureBuildCacheRetention(ctx, policy)
	return diskheadroom.EnsureDiskHeadroomWith(ctx, policy, diskheadroom.DockerRootDiskBytes, diskheadroom.DockerReclaimableBytes, diskheadroom.DockerBuildCacheReclaimable, diskheadroom.RunDiskHeadroomPrune)
}
