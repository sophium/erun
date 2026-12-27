package clouddefaults

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	sdkconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/ssocreds"
	"github.com/aws/aws-sdk-go-v2/service/sso"
	"github.com/aws/aws-sdk-go-v2/service/ssooidc"
	"github.com/aws/aws-sdk-go-v2/service/ssooidc/types"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/core"
)

type ssoSession struct{ start, region, path string }

func awsConfigPath() string {
	if path := os.Getenv("AWS_CONFIG_FILE"); path != "" {
		return path
	}
	return sdkconfig.DefaultSharedConfigFilename()
}

func desktopSession(ctx context.Context, profile string) (ssoSession, error) {
	if profile == "" {
		profile = sdkconfig.DefaultSharedConfigProfile
	}
	shared, err := sdkconfig.LoadSharedConfigProfile(ctx, profile, func(o *sdkconfig.LoadSharedConfigOptions) {
		o.ConfigFiles = []string{awsConfigPath()}
		if path := os.Getenv("AWS_SHARED_CREDENTIALS_FILE"); path != "" {
			o.CredentialsFiles = []string{path}
		}
	})
	if err != nil {
		return ssoSession{}, err
	}
	start, region, key := shared.SSOStartURL, shared.SSORegion, shared.SSOStartURL
	if shared.SSOSession != nil {
		start, region, key = shared.SSOSession.SSOStartURL, shared.SSOSession.SSORegion, shared.SSOSessionName
	}
	if start == "" || region == "" || key == "" {
		return ssoSession{}, fmt.Errorf("AWS profile %q has no SSO start URL or region", profile)
	}
	path, err := ssocreds.StandardCachedTokenFilepath(key)
	return ssoSession{start, region, path}, err
}

const deviceGrant = "urn:ietf:params:oauth:grant-type:device_code"

func desktopSSOLogin(ctx core.Context, profile string) error {
	parent, cancel := context.WithTimeout(ctx.OperationContext(), 15*time.Minute)
	defer cancel()
	session, err := desktopSession(parent, profile)
	if err != nil {
		return err
	}
	client := ssooidc.NewFromConfig(aws.Config{Region: session.region, Credentials: aws.AnonymousCredentials{}})
	reg, err := client.RegisterClient(parent, &ssooidc.RegisterClientInput{ClientName: aws.String("erun desktop"), ClientType: aws.String("public"), GrantTypes: []string{deviceGrant, "refresh_token"}, Scopes: []string{"sso:account:access"}})
	if err != nil {
		return fmt.Errorf("register AWS SSO client: %w", err)
	}
	device, err := client.StartDeviceAuthorization(parent, &ssooidc.StartDeviceAuthorizationInput{ClientId: reg.ClientId, ClientSecret: reg.ClientSecret, StartUrl: &session.start})
	if err != nil {
		return fmt.Errorf("start AWS SSO authorization: %w", err)
	}
	if err = showSSOPrompt(ctx.Stdout, device); err != nil {
		return err
	}
	token, err := waitSSOToken(parent, client, reg, device)
	if err != nil {
		return err
	}
	return session.save(reg, token)
}

func showSSOPrompt(out io.Writer, d *ssooidc.StartDeviceAuthorizationOutput) error {
	if out != nil {
		_, _ = fmt.Fprintf(out, "To sign in to AWS, visit %s and confirm code %s.\n", aws.ToString(d.VerificationUri), aws.ToString(d.UserCode))
	}
	target := aws.ToString(d.VerificationUriComplete)
	if target == "" {
		target = aws.ToString(d.VerificationUri)
	}
	if err := openERunLoginBrowser(target); err != nil && out == nil {
		return err
	}
	return nil
}

type tokenClient interface {
	CreateToken(context.Context, *ssooidc.CreateTokenInput, ...func(*ssooidc.Options)) (*ssooidc.CreateTokenOutput, error)
}

func waitSSOToken(parent context.Context, client tokenClient, reg *ssooidc.RegisterClientOutput, d *ssooidc.StartDeviceAuthorizationOutput) (*ssooidc.CreateTokenOutput, error) {
	ctx, cancel := context.WithTimeout(parent, time.Duration(d.ExpiresIn)*time.Second)
	defer cancel()
	interval := time.Duration(max(1, d.Interval)) * time.Second
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(interval):
		}
		token, err := client.CreateToken(ctx, &ssooidc.CreateTokenInput{ClientId: reg.ClientId, ClientSecret: reg.ClientSecret, DeviceCode: d.DeviceCode, GrantType: aws.String(deviceGrant)})
		var pending *types.AuthorizationPendingException
		var slow *types.SlowDownException
		switch {
		case errors.As(err, &pending):
			continue
		case errors.As(err, &slow):
			interval += 5 * time.Second
		default:
			return token, err
		}
	}
}

func (s ssoSession) save(reg *ssooidc.RegisterClientOutput, token *ssooidc.CreateTokenOutput) error {
	if aws.ToString(token.AccessToken) == "" || token.ExpiresIn <= 0 {
		return errors.New("AWS SSO returned an invalid token")
	}
	data, err := json.Marshal(map[string]any{
		"startUrl": s.start, "region": s.region, "clientId": reg.ClientId, "clientSecret": reg.ClientSecret,
		"registrationExpiresAt": time.Unix(reg.ClientSecretExpiresAt, 0).UTC().Format(time.RFC3339),
		"accessToken":           token.AccessToken, "refreshToken": aws.ToString(token.RefreshToken),
		"expiresAt": time.Now().UTC().Add(time.Duration(token.ExpiresIn) * time.Second).Format(time.RFC3339),
	})
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	return config.WriteFileAtomic(s.path, data, config.ConfigFilePerm)
}

func desktopSSOLogout(ctx context.Context, profile string) error {
	session, err := desktopSession(ctx, profile)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(session.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var cached struct {
		AccessToken string    `json:"accessToken"`
		ExpiresAt   time.Time `json:"expiresAt"`
	}
	if err = json.Unmarshal(data, &cached); err != nil {
		return err
	}
	if cached.AccessToken != "" && time.Now().Before(cached.ExpiresAt) {
		client := sso.NewFromConfig(aws.Config{Region: session.region, Credentials: aws.AnonymousCredentials{}})
		if _, err = client.Logout(ctx, &sso.LogoutInput{AccessToken: &cached.AccessToken}); err != nil {
			return err
		}
	}
	return os.Remove(session.path)
}

// Patch just the selected profile so nested settings, comments and other
// profiles survive an SSO setup without an aws configure subprocess.
func writeSSOProfile(profile string, settings []profileSetting) error {
	if strings.ContainsAny(profile, "[]\r\n") {
		return errors.New("invalid AWS profile name")
	}
	path := awsConfigPath()
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	updated, err := patchSSOProfile(string(data), profile, settings)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return config.WriteFileAtomic(path, []byte(updated), config.ConfigFilePerm)
}

type profileSetting struct{ key, value string }

func patchSSOProfile(input, profile string, settings []profileSetting) (string, error) {
	section := "[profile " + profile + "]"
	if profile == "default" {
		section = "[default]"
	}
	newline := "\n"
	if strings.Contains(input, "\r\n") {
		newline = "\r\n"
	}
	lines := strings.Split(strings.TrimSuffix(input, newline), newline)
	start, end := -1, len(lines)
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "[") {
			continue
		}
		if start >= 0 {
			end = i
			break
		}
		if trimmed == section {
			start = i + 1
		}
	}
	if start < 0 {
		lines = append(lines, section)
		start, end = len(lines), len(lines)
	}
	body, err := mergeSSOSettings(lines[start:end], settings)
	if err != nil {
		return "", err
	}
	result := append([]string(nil), lines[:start]...)
	result = append(result, body...)
	return strings.Join(append(result, lines[end:]...), newline) + newline, nil
}

func mergeSSOSettings(lines []string, settings []profileSetting) ([]string, error) {
	result := append([]string(nil), lines...)
	for _, setting := range settings {
		if strings.ContainsAny(setting.value, "\r\n") {
			return nil, errors.New("invalid line break in AWS profile setting")
		}
		entry := setting.key + " = " + setting.value
		found := false
		for i, line := range result {
			key, _, ok := strings.Cut(line, "=")
			if ok && strings.TrimSpace(key) == setting.key {
				result[i] = entry
				found = true
			}
		}
		if !found {
			result = append(result, entry)
		}
	}
	return result, nil
}
