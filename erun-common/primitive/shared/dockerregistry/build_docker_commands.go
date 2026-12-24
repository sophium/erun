package dockerregistry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/sophium/erun/erun-common/base/core"
	"github.com/sophium/erun/erun-common/base/model"
	registrypkg "github.com/sophium/erun/erun-common/infra/registry"
	"github.com/sophium/erun/erun-common/primitive/shared/dockerspec"
)

func shouldRetryAfterGHCRNamespaceLogin(err error, tag string, stdout, stderr io.Writer) bool {
	var authErr model.DockerRegistryAuthError
	if !errors.As(err, &authErr) {
		return false
	}
	if !IsDockerCreatePackageDenied(authErr.Message) {
		return false
	}
	ok, loginErr := TryGHCRNamespaceLogin(tag, stdout, stderr)
	return loginErr == nil && ok
}

func DockerImageExists(tag string) (bool, error) {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return false, nil
	}
	err := registrypkg.Docker(context.Background(), []string{"image", "inspect", tag}, nil, nil, nil)
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) || err != nil && strings.Contains(strings.ToLower(err.Error()), "no such") {
		return false, nil
	}
	return err == nil, err
}

func DockerManifestExists(tag string, insecure bool) (bool, error) {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return false, nil
	}
	args := append(dockerspec.DockerManifestArgs("inspect", insecure), tag)
	err := registrypkg.Docker(context.Background(), args, nil, nil, nil)
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) || err != nil && (strings.Contains(err.Error(), "no such manifest") || strings.Contains(err.Error(), "manifest unknown")) {
		return false, nil
	}
	return err == nil, err
}

// DockerPushUnknownBlobRetries absorbs a concurrent publisher whose in-flight
// layer upload makes our manifest fail with "unknown blob".
const DockerPushUnknownBlobRetries = 2

// dockerPushUnknownBlobBackoff is multiplied by the attempt number.
const dockerPushUnknownBlobBackoff = 2 * time.Second

type dockerPushWaitFunc func(attempt int)

func DockerImagePusher(tag string, verbosity int, stdout, stderr io.Writer) error {
	return PushDockerImageWithRetries(tag, verbosity, stdout, stderr, func(attempt int) {
		time.Sleep(time.Duration(attempt) * dockerPushUnknownBlobBackoff)
	})
}

// PushDockerImageWithRetries retries only a GHCR scope failure (after
// re-login) and the unknown-blob race; anything else returns at once.
func PushDockerImageWithRetries(tag string, verbosity int, stdout, stderr io.Writer, wait dockerPushWaitFunc) error {
	err := RunDockerPushOnce(tag, verbosity, stdout, stderr)
	if err == nil {
		return nil
	}
	if shouldRetryAfterGHCRNamespaceLogin(err, tag, stdout, stderr) {
		if retryErr := RunDockerPushOnce(tag, verbosity, stdout, stderr); retryErr == nil {
			return nil
		} else {
			err = retryErr
		}
	}
	for attempt := 1; attempt <= DockerPushUnknownBlobRetries && IsDockerUnknownBlobError(err.Error()); attempt++ {
		_, _ = fmt.Fprintf(stderr, "==> push of %s was rejected with an unknown blob, which a concurrent publisher pushing the same repository can cause while its layer upload is still committing; re-pushing (%d/%d)\n", tag, attempt, DockerPushUnknownBlobRetries)
		wait(attempt)
		if retryErr := RunDockerPushOnce(tag, verbosity, stdout, stderr); retryErr == nil {
			return nil
		} else {
			err = retryErr
		}
	}
	return err
}

func RunDockerPushOnce(tag string, verbosity int, stdout, stderr io.Writer) error {
	args := dockerspec.DockerPushArgs(tag, verbosity)
	capture := &core.CommandOutputCapture{}
	err := registrypkg.Docker(context.Background(), args, nil, core.TeeWriter(stdout, &capture.Stdout), core.TeeWriter(stderr, &capture.Stderr))
	if err == nil {
		return nil
	}

	message := capture.Combined()
	if !core.HasBinaryOverride("docker") {
		message = strings.TrimSpace(message + " " + err.Error())
	}
	if IsDockerPushAuthorizationError(message) {
		return model.DockerRegistryAuthError{
			Tag:      tag,
			Registry: registrypkg.DockerRegistryFromImageTag(tag),
			Message:  strings.TrimSpace(message),
			Err:      err,
		}
	}
	return dockerPushError{tag: tag, err: err, message: message}
}

// dockerPushError names the tag a bare registry response belongs to.
type dockerPushError struct {
	tag     string
	err     error
	message string
}

func (e dockerPushError) Error() string {
	msg := strings.TrimSpace(e.message)
	if msg == "" {
		return fmt.Sprintf("docker push %s: %s", e.tag, e.err.Error())
	}
	return fmt.Sprintf("docker push %s: %s: %s", e.tag, e.err.Error(), msg)
}

func (e dockerPushError) Unwrap() error {
	return e.err
}

// TryGHCRNamespaceLogin re-authenticates as the gh user owning the namespace.
func TryGHCRNamespaceLogin(tag string, stdout, stderr io.Writer) (bool, error) {
	if !registrypkg.IsGHCRRegistry(registrypkg.DockerRegistryFromImageTag(tag)) {
		return false, nil
	}
	namespace := registrypkg.DockerNamespaceFromTag(tag)
	if namespace == "" {
		return false, nil
	}
	token, ok := registrypkg.ResolveGHCRTokenViaGH(namespace)
	if !ok {
		return false, nil
	}

	if err := registrypkg.Docker(context.Background(), []string{"login", "ghcr.io", "-u", namespace, "--password-stdin"}, strings.NewReader(token), stdout, stderr); err != nil {
		return false, err
	}
	return true, nil
}

func GHCLIAvailable() bool {
	_, err := exec.LookPath("gh")
	return err == nil
}

// CaptureGHValue treats an unusable gh login as no credential, not an error.
func CaptureGHValue(args ...string) (string, bool) {
	value, err := registrypkg.CaptureGHCommand(args...)
	if err != nil {
		return "", false
	}
	value = strings.TrimSpace(value)
	return value, value != ""
}
