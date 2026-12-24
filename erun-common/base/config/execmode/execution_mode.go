package execmode

import (
	"strings"

	"github.com/sophium/erun/erun-common/base/core"

	configpkg "github.com/sophium/erun/erun-common/base/config"
)

// Operations that can call a Go library instead of a CLI, keyed per operation
// since a tool is rarely ported whole. The trace shows the CLI either way.
const (
	ExecutionModeSubprocess = "subprocess"
	ExecutionModeLibrary    = "library"
)

var knownExecutionOperations = []string{
	"aws-sts",
	"aws-sts-web-identity-token",
	"aws-export-credentials",
	"kubectl-namespace-get",
	"kubectl-pvc-get",
	"kubectl-secret-get",
	"kubectl-pod-get",
	"kubectl-deployment-get",
	"kubectl-deployment-wait",
	"kubectl-secret-apply",
	"kubectl-pod-watch",
	"kubectl-context-configure",
}

// ExecutionModeFor resolves an operation's mode. Known operations with a
// library implementation default to library; unknown values remain subprocess.
func ExecutionModeFor(config configpkg.ERunConfig, operation string) string {
	configured, ok := config.Execution.Modes[operation]
	if ok {
		if strings.ToLower(strings.TrimSpace(configured)) == ExecutionModeLibrary {
			return ExecutionModeLibrary
		}
		return ExecutionModeSubprocess
	}
	if hasLibraryImplementation(operation) {
		return ExecutionModeLibrary
	}
	return ExecutionModeSubprocess
}

func hasLibraryImplementation(operation string) bool {
	for _, known := range knownExecutionOperations {
		if operation == known {
			return true
		}
	}
	return false
}

// CurrentExecutionMode resolves operation's mode from the root config. Known
// operations default to library even when the config cannot be read.
func CurrentExecutionMode(operation string) string {
	tool, _, _ := strings.Cut(operation, "-")
	config, _, err := configpkg.LoadERunConfig()
	if _, explicit := config.Execution.Modes[operation]; !explicit && hasLibraryImplementation(operation) && core.HasBinaryOverride(tool) {
		return ExecutionModeSubprocess
	}
	if err != nil {
		if hasLibraryImplementation(operation) {
			return ExecutionModeLibrary
		}
		return ExecutionModeSubprocess
	}
	return ExecutionModeFor(config, operation)
}

// ExecutionModeStatus is one operation's resolved mode, for `erun doctor`.
type ExecutionModeStatus struct {
	Operation string
	Mode      string
}

// ExecutionModeReport lists every operation's resolved mode for `erun doctor`.
func ExecutionModeReport(config configpkg.ERunConfig) []ExecutionModeStatus {
	statuses := make([]ExecutionModeStatus, 0, len(knownExecutionOperations))
	for _, operation := range knownExecutionOperations {
		statuses = append(statuses, ExecutionModeStatus{
			Operation: operation,
			Mode:      ExecutionModeFor(config, operation),
		})
	}
	return statuses
}
