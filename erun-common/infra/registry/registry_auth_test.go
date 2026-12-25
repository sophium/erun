package registry

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func b64Auth(userPass string) string {
	return base64.StdEncoding.EncodeToString([]byte(userPass))
}

func writeDockerConfig(t *testing.T, contents string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(contents), 0o600); err != nil {
		t.Fatalf("write docker config: %v", err)
	}
	return dir
}

func useDockerConfigDir(t *testing.T, dir string) {
	t.Helper()
	prev := DockerConfigDir
	DockerConfigDir = func() string { return dir }
	t.Cleanup(func() { DockerConfigDir = prev })
}

func useCredentialHelper(t *testing.T, fn func(binaryPath, serverURL string) ([]byte, error)) {
	t.Helper()
	prev := runDockerCredentialHelper
	runDockerCredentialHelper = fn
	t.Cleanup(func() { runDockerCredentialHelper = prev })
}

// useCredentialHelperPaths keeps tests independent of installed runtimes.
func useCredentialHelperPaths(t *testing.T, fn func(helper string) []string) {
	t.Helper()
	prev := dockerCredentialHelperPaths
	dockerCredentialHelperPaths = fn
	t.Cleanup(func() { dockerCredentialHelperPaths = prev })
}

func useGHToken(t *testing.T, fn func(owner string) (string, bool)) {
	t.Helper()
	prev := ResolveGHCRTokenViaGH
	ResolveGHCRTokenViaGH = fn
	t.Cleanup(func() { ResolveGHCRTokenViaGH = prev })
}

func TestResolveRegistryBasicAuthCredsStore(t *testing.T) {
	dir := writeDockerConfig(t, `{"auths":{"ghcr.io":{}},"credsStore":"osxkeychain"}`)
	useDockerConfigDir(t, dir)
	useCredentialHelperPaths(t, func(helper string) []string {
		if helper != "osxkeychain" {
			t.Fatalf("helper = %q, want osxkeychain", helper)
		}
		return []string{"docker-credential-osxkeychain"}
	})
	useCredentialHelper(t, func(string, string) ([]byte, error) {
		return []byte(`{"ServerURL":"ghcr.io","Username":"sophium","Secret":"tok"}`), nil
	})

	auth, ok := resolveRegistryBasicAuth("ghcr.io")
	if !ok || auth.Username != "sophium" || auth.Secret != "tok" {
		t.Fatalf("got %+v ok=%v, want sophium/tok", auth, ok)
	}
}

func TestResolveRegistryBasicAuthCredHelperOverridesStore(t *testing.T) {
	dir := writeDockerConfig(t, `{"credsStore":"store","credHelpers":{"ghcr.io":"perhost"}}`)
	useDockerConfigDir(t, dir)
	var gotHelper string
	useCredentialHelperPaths(t, func(helper string) []string {
		gotHelper = helper
		return []string{"docker-credential-" + helper}
	})
	useCredentialHelper(t, func(string, string) ([]byte, error) {
		return []byte(`{"Username":"u","Secret":"p"}`), nil
	})

	if _, ok := resolveRegistryBasicAuth("ghcr.io"); !ok {
		t.Fatal("expected credential")
	}
	if gotHelper != "perhost" {
		t.Fatalf("helper = %q, want perhost (per-host override beats credsStore)", gotHelper)
	}
}

func TestResolveRegistryBasicAuthHelperMissFallsBackToInline(t *testing.T) {
	dir := writeDockerConfig(t, fmt.Sprintf(`{"auths":{"ghcr.io":{"auth":%q}},"credsStore":"store"}`, b64Auth("bob:pw")))
	useDockerConfigDir(t, dir)
	useCredentialHelperPaths(t, func(string) []string { return []string{"docker-credential-store"} })
	useCredentialHelper(t, func(string, string) ([]byte, error) {
		return nil, fmt.Errorf("credentials not found in native keychain")
	})

	auth, ok := resolveRegistryBasicAuth("ghcr.io")
	if !ok || auth.Username != "bob" || auth.Secret != "pw" {
		t.Fatalf("got %+v ok=%v, want bob/pw", auth, ok)
	}
}

// Several runtimes ship the same helper; resolution must try each.
func TestCredentialFromHelperTriesAllBinaries(t *testing.T) {
	dir := writeDockerConfig(t, `{"auths":{"ghcr.io":{}},"credsStore":"osxkeychain"}`)
	useDockerConfigDir(t, dir)
	useCredentialHelperPaths(t, func(string) []string {
		return []string{"/dud/docker-credential-osxkeychain", "/works/docker-credential-osxkeychain"}
	})
	useCredentialHelper(t, func(binaryPath, _ string) ([]byte, error) {
		if strings.Contains(binaryPath, "/works/") {
			return []byte(`{"Username":"sophium","Secret":"tok"}`), nil
		}
		return []byte(`{}`), nil // the other runtime's helper: no secret for this host
	})

	auth, ok := resolveRegistryBasicAuth("ghcr.io")
	if !ok || auth.Username != "sophium" || auth.Secret != "tok" {
		t.Fatalf("got %+v ok=%v, want the credential from the second (working) helper", auth, ok)
	}
}

func TestResolveRegistryBasicAuthNoConfig(t *testing.T) {
	useDockerConfigDir(t, t.TempDir()) // dir exists but has no config.json
	if auth, ok := resolveRegistryBasicAuth("ghcr.io"); ok {
		t.Fatalf("expected no credential, got %+v", auth)
	}
}

func TestResolveRegistryBasicAuthDockerHubLegacyKey(t *testing.T) {
	dir := writeDockerConfig(t, fmt.Sprintf(`{"auths":{"https://index.docker.io/v1/":{"auth":%q}}}`, b64Auth("hubuser:hubpw")))
	useDockerConfigDir(t, dir)
	auth, ok := resolveRegistryBasicAuth("index.docker.io")
	if !ok || auth.Username != "hubuser" {
		t.Fatalf("got %+v ok=%v, want hubuser via legacy v1 key", auth, ok)
	}
}

func TestResolveGHCRBasicAuthFallsBackToGH(t *testing.T) {
	useDockerConfigDir(t, t.TempDir()) // no docker cred
	useGHToken(t, func(owner string) (string, bool) {
		if owner != "sophium" {
			t.Fatalf("owner = %q, want sophium", owner)
		}
		return "ghtok", true
	})

	auth, ok := resolveGHCRBasicAuth("sophium")
	if !ok || auth.Username != "sophium" || auth.Secret != "ghtok" {
		t.Fatalf("got %+v ok=%v, want sophium/ghtok", auth, ok)
	}
}

func TestResolveGHCRBasicAuthPrefersDockerOverGH(t *testing.T) {
	dir := writeDockerConfig(t, fmt.Sprintf(`{"auths":{"ghcr.io":{"auth":%q}}}`, b64Auth("dockeruser:dockerpw")))
	useDockerConfigDir(t, dir)
	useGHToken(t, func(string) (string, bool) {
		t.Fatal("gh fallback must not run when docker has a credential")
		return "", false
	})

	auth, ok := resolveGHCRBasicAuth("sophium")
	if !ok || auth.Username != "dockeruser" {
		t.Fatalf("got %+v ok=%v, want docker credential", auth, ok)
	}
}

func TestResolveGHCRBasicAuthUsesGithubTokenWhenGhTokenEmpty(t *testing.T) {
	useDockerConfigDir(t, t.TempDir())
	useGHToken(t, func(string) (string, bool) { return "", false })
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "ghenv")

	auth, ok := resolveGHCRBasicAuth("")
	if !ok || auth.Username != "x-access-token" || auth.Secret != "ghenv" {
		t.Fatalf("got %+v ok=%v, want x-access-token/ghenv", auth, ok)
	}
}

func TestResolveGHCRBasicAuthPrefersDockerOverEnvToken(t *testing.T) {
	dir := writeDockerConfig(t, fmt.Sprintf(`{"auths":{"ghcr.io":{"auth":%q}}}`, b64Auth("dockeruser:dockerpw")))
	useDockerConfigDir(t, dir)
	useGHToken(t, func(string) (string, bool) {
		t.Fatal("gh fallback must not run when docker has a credential")
		return "", false
	})
	t.Setenv("GH_TOKEN", "envtok")

	auth, ok := resolveGHCRBasicAuth("sophium")
	if !ok || auth.Username != "dockeruser" {
		t.Fatalf("got %+v ok=%v, want docker credential", auth, ok)
	}
}

func TestDockerKeychainDoesNotLaunchUtility(t *testing.T) {
	old := readNativeDockerCredential
	defer func() { readNativeDockerCredential = old }()
	t.Setenv("ERUN_DOCKER_CREDENTIAL_OSXKEYCHAIN_BIN", "")
	readNativeDockerCredential = func(server string) ([]byte, error) { return []byte(server), nil }
	got, err := execDockerCredentialHelper("/missing/docker-credential-osxkeychain", "registry.example")
	if err != nil || string(got) != "registry.example" {
		t.Fatalf("native lookup: %q, %v", got, err)
	}
}

func TestDockerKeychainInteractionStopsRetries(t *testing.T) {
	t.Setenv("ERUN_DOCKER_CREDENTIAL_OSXKEYCHAIN_BIN", "")
	useDockerConfigDir(t, writeDockerConfig(t, fmt.Sprintf(`{"credsStore":"osxkeychain","auths":{"registry.example":{"auth":"%s"}}}`, b64Auth("fallback:token"))))
	useCredentialHelperPaths(t, func(string) []string {
		return []string{"/one/docker-credential-osxkeychain", "/two/docker-credential-osxkeychain"}
	})
	calls := 0
	useCredentialHelper(t, func(string, string) ([]byte, error) {
		calls++
		return []byte(`{"Username":"explicit","Secret":"example"}`), nil
	})
	for i := 0; i < 3; i++ {
		auth, ok := registryAuthForProcess("registry.example", true)
		if calls != 0 || !ok || auth.Username != "fallback" {
			t.Fatalf("calls=%d fallback=%v", calls, ok)
		}
	}
	if auth, ok := registryAuthForProcess("registry.example", false); !ok || auth.Username != "explicit" || calls != 1 {
		t.Fatal("CLI lost configured helper")
	}
	t.Setenv("ERUN_DOCKER_CREDENTIAL_OSXKEYCHAIN_BIN", "/selected")
	if auth, ok := registryAuthForProcess("registry.example", true); !ok || auth.Username != "explicit" || calls != 2 {
		t.Fatal("desktop ignored explicit override")
	}
}
