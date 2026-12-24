package main

import (
	"context"
	"io"
	"strings"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/command/lifecycle/reconnect"
	"github.com/sophium/erun/erun-ui/internal/commandtrace"
)

type reconnectLines func(string)

func (send reconnectLines) Write(data []byte) (int, error) {
	if send != nil {
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if line != "" {
				send(line)
			}
		}
	}
	return len(data), nil
}

// Reconnect has no deployment, wake, alias, activity or interactive shell
// steps. Use one cancellable deployment read for both presence and scale.
func reconnectDesktop(ctx context.Context, result config.OpenResult, onLine func(string)) error {
	commandtrace.Command("erun", "open", result.Tenant, result.Environment, "--no-shell", "--no-alias-prompt", "--reconnect")
	trace := core.Context{Parent: ctx, Logger: core.NewLoggerWithWriters(core.VerbosityInfo, io.Discard, io.Discard).WithTraceSink(reconnectLines(onLine)), Command: "erun open"}
	return reconnect.Run(trace, result)
}
