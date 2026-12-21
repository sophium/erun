package commandtrace

import (
	"log"
	"path/filepath"
	"sync"

	"github.com/sophium/erun/erun-common/base/core"
)

var traced sync.Map

// Command records the CLI-equivalent command for an in-process desktop operation.
// Repeated background polls are logged once per distinct command per app run.
func Command(name string, args ...string) {
	InDirectory("", name, args...)
}

func InDirectory(dir, name string, args ...string) {
	line := preview(dir, name, args)
	if _, loaded := traced.LoadOrStore(line, struct{}{}); loaded {
		return
	}
	log.Printf("trace: %s", line)
}

// Shell programs can contain literal credentials even when no flag names
// identify them. Keep the executable and flags, never the script or its data.
func preview(dir, name string, args []string) string {
	redacted := core.RedactRawCommandArgs(args)
	for i, arg := range args {
		if arg != "-c" && arg != "-lc" && arg != "-ilc" {
			continue
		}
		shell := name
		if i > 0 {
			shell = args[i-1]
		}
		switch filepath.Base(shell) {
		case "sh", "bash", "zsh", "fish", "dash", "ksh":
			if i+1 < len(args) {
				redacted = append(redacted[:i+1], "<redacted>")
			}
			return core.FormatShellCommand(dir, name, redacted...)
		}
	}
	return core.FormatShellCommand(dir, name, redacted...)
}
