package observe

import (
	"fmt"

	shared "github.com/sophium/erun/erun-common/primitive/shared/observe"
)

func RunObserveKubectl(args []string) ([]byte, string, error) { return shared.RunObserveKubectl(args) }
func KubectlErrorMessage(err error, stderr string) error {
	if stderr == "" {
		return err
	}
	if sanitized := SanitizeKubectlFailureOutput(stderr); sanitized != "" {
		return fmt.Errorf("%w: %s", err, sanitized)
	}
	return fmt.Errorf("%w: %s", err, stderr)
}
