package shell

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/core"
)

func TestShellTraceMatchesDryRunCommandsWithoutCLI(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	req := config.ShellLaunchParams{Tenant: "example", Environment: "test", KubernetesContext: "context with spaces", Namespace: "example-test", AppSession: "open-0"}
	var live, dry bytes.Buffer
	ctx := core.Context{Logger: core.NewLoggerWithWriters(core.VerbosityInfo, io.Discard, io.Discard).WithTraceSink(&live)}
	TraceShellPreview(ctx, req)
	ctx.DryRun = true
	ctx.Logger = ctx.Logger.WithTraceSink(&dry)
	TraceShellPreview(ctx, req)
	if !strings.HasPrefix(dry.String(), live.String()) || !strings.Contains(live.String(), "kubectl") || !strings.Contains(live.String(), "exec -it") || !strings.Contains(live.String(), "<bootstrap-script>") {
		t.Fatalf("unexpected live command preview: %q", live.String())
	}
}
