//go:build darwin && cgo

package registry

import "testing"

func TestDockerKeychainUnavailableWithoutHelper(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("ERUN_DOCKER_CREDENTIAL_OSXKEYCHAIN_BIN", "")
	useDockerConfigDir(t, writeDockerConfig(t, `{"credHelpers":{"registry.example":"osxkeychain"}}`))
	useCredentialHelperPaths(t, func(string) []string { t.Fatal("desktop attempted helper discovery"); return nil })
	if _, ok := registryAuthForProcess("registry.example", true); ok {
		t.Fatal("unexpected credential")
	}
}
