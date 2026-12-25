//go:build darwin && cgo

package registry

import "testing"

func TestDockerKeychainUnavailableWithoutHelper(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("ERUN_DOCKER_CREDENTIAL_OSXKEYCHAIN_BIN", "")
	for _, server := range []string{"https://unconfigured.invalid:5000/v1/", "http://unconfigured.invalid", "https://example.invalid:99999", "https://example.invalid/%00"} {
		if data, err := execDockerCredentialHelper("docker-credential-osxkeychain", server); err == nil || len(data) != 0 {
			t.Fatal("unexpected credential for invalid or missing registry")
		}
	}
}
