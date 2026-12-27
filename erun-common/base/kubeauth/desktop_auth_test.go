package kubeauth

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd/api"
)

func TestDesktopEKSTokenWithoutAWSCLI(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("AWS_CONFIG_FILE", dir+"/config")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", dir+"/credentials")
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "example")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	provider := &api.ExecConfig{Command: "aws", Args: []string{"--region", "eu-west-2", "eks", "get-token", "--cluster-name", "example", "--output", "json"}}
	c := desktopAuth(&rest.Config{ExecProvider: provider})
	if c.ExecProvider != nil || c.WrapTransport == nil {
		t.Fatal("external credential plugin retained")
	}
	tr, ok := c.WrapTransport(nil).(*eksTransport)
	if !ok {
		t.Fatal("missing EKS transport")
	}
	token, err := tr.get(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	assertEKSToken(t, token)
	tr.until = time.Time{}
	tr.token = "stale"
	refreshed, err := tr.get(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	assertEKSToken(t, refreshed)
}

func assertEKSToken(t *testing.T, token string) {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(token, "k8s-aws-v1."))
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Host != "sts.eu-west-2.amazonaws.com" || q.Get("Action") != "GetCallerIdentity" || q.Get("X-Amz-Expires") != "60" || !strings.Contains(q.Get("X-Amz-SignedHeaders"), "x-k8s-aws-id") {
		t.Fatal("unexpected signed request")
	}
}

func TestUnsupportedDesktopPluginDoesNotExecute(t *testing.T) {
	for _, p := range []api.ExecConfig{{Command: "other"}, {Command: "aws", Args: []string{"s3", "ls"}}, {Command: "aws", Args: []string{"eks", "get-token"}}} {
		c := desktopAuth(&rest.Config{ExecProvider: &p})
		if c.ExecProvider != nil || parseEKS(&p).err == nil {
			t.Errorf("accepted unsupported credential plugin %v", p.Args)
		}
	}
}
