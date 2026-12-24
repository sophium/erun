package push

import (
	"context"
	"fmt"
	"strings"

	"github.com/sophium/erun/erun-common/infra/registry"

	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/infra/helm"
	"github.com/sophium/erun/erun-common/primitive/shared/dockerspec"
)

// VerifyPublishedDockerImage re-resolves the pushed manifest, the only proof
// the image exists.
func VerifyPublishedDockerImage(ctx core.Context, tag string, insecure bool) error {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return nil
	}
	spec := helm.CommandSpec{Name: "docker", Args: append(dockerspec.DockerManifestArgs("inspect", insecure), tag)}
	ctx.TraceCommand(spec.Dir, spec.Name, spec.Args...)
	if ctx.DryRun {
		return nil
	}
	if err := helm.ReadBackPublishedArtifact(ctx, "image "+tag, func() (string, error) {
		var out strings.Builder
		err := registry.Docker(context.Background(), spec.Args, nil, &out, ctx.Stderr)
		if err != nil {
			return out.String() + " " + err.Error(), err
		}
		return out.String(), nil
	}); err != nil {
		return fmt.Errorf("verify published image %s: %w", tag, err)
	}
	ctx.Info("==> Verified published image " + tag)
	return nil
}
