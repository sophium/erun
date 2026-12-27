package clouddefaults

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssooidc"
)

func TestDesktopSSOProfileWithoutAWSCLI(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	path := filepath.Join(dir, "config")
	t.Setenv("AWS_CONFIG_FILE", path)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
	before := "[profile demo]\r\nregion = old\r\n[profile another]\r\n# retain\r\nregion = eu-west-2\r\n"
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	settings := []profileSetting{{"sso_start_url", "https://example.invalid/start"}, {"sso_region", "eu-west-2"}, {"region", "eu-west-1"}, {"sso_account_id", "123456789012"}, {"sso_role_name", "example"}}
	if err := writeSSOProfile("demo", settings); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(data), "[profile another]\r\n# retain\r\nregion = eu-west-2\r\n") || strings.Contains(string(data), "old") {
		t.Fatal("unexpected profile changes")
	}
	session, err := desktopSession(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	session.path = filepath.Join(dir, "cache", "token.json")
	if err = session.save(&ssooidc.RegisterClientOutput{}, &ssooidc.CreateTokenOutput{AccessToken: aws.String("test"), ExpiresIn: 600}); err != nil {
		t.Fatal(err)
	}
	checkTokenPermissions(t, session.path)
}

func checkTokenPermissions(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Fatal("token permissions")
	}
}

func TestSSOPollCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := waitSSOToken(ctx, nil, nil, &ssooidc.StartDeviceAuthorizationOutput{ExpiresIn: 60})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}
