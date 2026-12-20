package commandtrace

import (
	"log"
	"sync"

	"github.com/sophium/erun/erun-common/base/core"
)

var traced sync.Map

// Command records the CLI-equivalent command for an in-process desktop operation.
// Repeated background polls are logged once per distinct command per app run.
func Command(name string, args ...string) {
	line := core.FormatShellCommand("", name, args...)
	if _, loaded := traced.LoadOrStore(line, struct{}{}); loaded {
		return
	}
	log.Printf("trace: %s", line)
}
