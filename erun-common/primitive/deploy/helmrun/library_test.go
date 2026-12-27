package helmrun

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sophium/erun/erun-common/base/seam/helmdeploy"
)

func TestPodFailureCancelsLibraryUpgrade(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	failure := &HelmReleaseContainerFailureError{Pod: "broken"}
	err := runWatchedUpgrade(ctx, helmdeploy.HelmDeployParams{}, func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }, func(context.Context, podWatchParams) podWatchOutcome { return podWatchOutcome{Failure: failure} })
	if !errors.Is(err, failure) || !errors.Is(failure.Err, context.Canceled) {
		t.Fatalf("watch outcome: %v, upgrade: %v", err, failure.Err)
	}
}
