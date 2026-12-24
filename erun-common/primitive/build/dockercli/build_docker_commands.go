package dockercli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	registrypkg "github.com/sophium/erun/erun-common/infra/registry"

	"github.com/sophium/erun/erun-common/base/core"
)

func runDockerSimpleCommand(args []string, stdout, stderr io.Writer) error {
	return registrypkg.Docker(context.Background(), args, nil, stdout, stderr)
}

// RunDockerSimpleCommandWithVerbosity emulates --quiet, replaying captured output only on error.
func RunDockerSimpleCommandWithVerbosity(args []string, verbosity int, stdout, stderr io.Writer) error {
	if verbosity >= core.VerbosityDebug {
		return runDockerSimpleCommand(args, stdout, stderr)
	}
	capture := new(bytes.Buffer)
	if err := runDockerSimpleCommand(args, capture, capture); err != nil {
		if output := strings.TrimSpace(capture.String()); output != "" {
			return fmt.Errorf("%w\n%s", err, output)
		}
		return err
	}
	return nil
}

func RunDockerTag(source, target string, stdout, stderr io.Writer) error {
	if err := tryDockerTag(source, target, stdout, stderr); err == nil {
		return nil
	} else if !dockerTagAlreadyExistsRace(err) {
		return err
	}
	// A stale manifest list can hold the target tag ("AlreadyExists"); clearing either kind may fail harmlessly.
	_ = runDockerSimpleCommand([]string{"manifest", "rm", target}, io.Discard, io.Discard)
	_ = runDockerSimpleCommand([]string{"image", "rm", "-f", target}, io.Discard, io.Discard)
	return tryDockerTag(source, target, stdout, stderr)
}

func tryDockerTag(source, target string, stdout, stderr io.Writer) error {
	capture := new(bytes.Buffer)
	if err := registrypkg.Docker(context.Background(), []string{"tag", source, target}, nil, stdout, core.TeeWriter(stderr, capture)); err != nil {
		message := capture.String()
		if message == "" {
			message = err.Error()
		}
		return dockerTagError{err: err, message: message}
	}
	return nil
}

type dockerTagError struct {
	err     error
	message string
}

func (e dockerTagError) Error() string {
	msg := strings.TrimSpace(e.message)
	if msg == "" || msg == e.err.Error() {
		return e.err.Error()
	}
	return fmt.Sprintf("%s: %s", e.err.Error(), msg)
}

func (e dockerTagError) Unwrap() error {
	return e.err
}

func dockerTagAlreadyExistsRace(err error) bool {
	var tagErr dockerTagError
	if !errors.As(err, &tagErr) {
		return false
	}
	return strings.Contains(tagErr.message, "AlreadyExists") ||
		strings.Contains(tagErr.message, "already exists")
}
