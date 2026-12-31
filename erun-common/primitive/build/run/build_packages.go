package run

import (
	"errors"

	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/base/seam/imagebuild"
	"github.com/sophium/erun/erun-common/primitive/build/order"
)

// RunWithPackageChecks shares the plain build's worker budget with the serial package checks.
func RunWithPackageChecks(ctx core.Context, builds []imagebuild.DockerBuildSpec, build imagebuild.DockerImageBuilderFunc, packages []model.LinuxPackageSpec, checks func(core.Context) error) error {
	jobs := resolveBuildJobs(ctx, len(builds)+1)
	if ctx.DryRun || ctx.SeparatePackageChecks || jobs <= 1 || !independentPackageWork(builds, packages) {
		if err := checks(ctx); err != nil {
			return err
		}
		return RunDockerBuilds(ctx, builds, build)
	}
	return runDockerBuilds(ctx.WithSerializedOutput(), builds, build, jobs, checks)
}

func (d *buildDispatch) runWithChecks(checks func(core.Context) error) error {
	// Reserve before launching images and return the slot immediately after the last package.
	d.slots <- struct{}{}
	done := make(chan error, 1)
	go func() {
		err := checks(d.ctx)
		<-d.slots
		done <- err
	}()
	d.run()
	packageErr := <-done
	return errors.Join(packageErr, d.report())
}

func independentPackageWork(builds []imagebuild.DockerBuildSpec, packages []model.LinuxPackageSpec) bool {
	for _, spec := range builds {
		if spec.Push {
			return false
		}
	}
	byTag := order.DockerBuildsByTag(builds)
	work := false
	for _, pkg := range packages {
		if pkg.Reuse && pkg.Fingerprint != "" {
			continue
		}
		if len(order.DockerfileLocalBaseImageTags(pkg.DockerfilePath, byTag)) > 0 {
			return false
		}
		work = true
	}
	return work
}
