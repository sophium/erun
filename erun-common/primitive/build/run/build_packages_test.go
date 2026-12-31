package run

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/base/seam/imagebuild"
)

func TestPackageAndImageShareBuildSlots(t *testing.T) {
	dir := t.TempDir()
	builds := []imagebuild.DockerBuildSpec{buildSpecFromDockerfile(t, dir, "first", "scratch"), buildSpecFromDockerfile(t, dir, "second", "scratch")}
	packages := []model.LinuxPackageSpec{{DockerfilePath: buildSpecFromDockerfile(t, dir, "desktop", "scratch").DockerfilePath}}
	var output bytes.Buffer
	ctx := dependencyContext(&output, &output)
	ctx.Logger = core.NewLoggerWithWriters(0, &output, &output).WithTraceSink(&output)
	ctx.BuildJobs = 2
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	var active atomic.Int32
	imageErr := errors.New("image failed")
	packageErr := errors.New("package failed")
	build := func(_ imagebuild.DockerBuildSpec, out, _ io.Writer) error {
		if active.Add(1) > 2 {
			t.Error("exceeded job budget")
		}
		defer active.Add(-1)
		started <- struct{}{}
		_, _ = fmt.Fprintln(out, "image")
		<-release
		return imageErr
	}
	checks := func(c core.Context) error {
		active.Add(1)
		defer active.Add(-1)
		defer close(release)
		select {
		case <-started:
			c.Info("desktop")
		case <-time.After(5 * time.Second):
			t.Error("image did not overlap package")
		}
		return packageErr
	}
	err := RunWithPackageChecks(ctx, builds, build, packages, checks)
	if !errors.Is(err, packageErr) || !errors.Is(err, imageErr) || active.Load() != 0 {
		t.Fatalf("did not join both failures: %v", err)
	}
}

func TestPackageFailureStopsSequentialBuild(t *testing.T) {
	dir := t.TempDir()
	builds := []imagebuild.DockerBuildSpec{buildSpecFromDockerfile(t, dir, "base", "scratch")}
	for _, tc := range []struct {
		name, from        string
		jobs              int
		preview, pressure bool
	}{
		{"one worker", "scratch", 1, false, false},
		{"preview", "scratch", 2, true, false},
		{"local base", "base", 2, false, false},
		{"disk pressure", "scratch", 2, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := dependencyContext(io.Discard, io.Discard)
			ctx.BuildJobs, ctx.DryRun = tc.jobs, tc.preview
			ctx.SeparatePackageChecks = tc.pressure
			packages := []model.LinuxPackageSpec{{DockerfilePath: buildSpecFromDockerfile(t, dir, "desktop", tc.from).DockerfilePath}}
			failure := errors.New("package failed")
			build := func(imagebuild.DockerBuildSpec, io.Writer, io.Writer) error { t.Error("unexpected image"); return nil }
			err := RunWithPackageChecks(ctx, builds, build, packages, func(core.Context) error { return failure })
			if !errors.Is(err, failure) {
				t.Fatalf("lost package failure: %v", err)
			}
		})
	}
}
