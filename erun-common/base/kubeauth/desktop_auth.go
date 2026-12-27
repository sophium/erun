// Package kubeauth handles credentials shared by desktop Kubernetes and Helm clients.
package kubeauth

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/spf13/pflag"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/clientcmd/api"

	"github.com/sophium/erun/erun-common/base/core"
)

type loaderInterface = clientcmd.ClientConfig

func Loader(loader clientcmd.ClientConfig) clientcmd.ClientConfig {
	if core.DesktopPolicyEnabled() {
		return desktopLoader{loader}
	}
	return loader
}

type desktopLoader struct{ loaderInterface }

func (l desktopLoader) ClientConfig() (*rest.Config, error) {
	c, err := l.loaderInterface.ClientConfig()
	if err != nil {
		return nil, err
	}
	return desktopAuth(c), nil
}

// DesktopGetter applies the same authentication to Helm discovery, mapping and
// resource operations. Preserve Helm's own transport settings.
func DesktopGetter(g genericclioptions.RESTClientGetter) genericclioptions.RESTClientGetter {
	if !core.DesktopPolicyEnabled() {
		return g
	}
	f, ok := g.(*genericclioptions.ConfigFlags)
	if !ok {
		return g
	}
	previous := f.WrapConfigFn
	return f.WithWrapConfigFn(func(c *rest.Config) *rest.Config {
		if previous != nil {
			c = previous(c)
		}
		return desktopAuth(c)
	})
}

func desktopAuth(c *rest.Config) *rest.Config {
	if c.ExecProvider == nil {
		return c
	}
	auth := parseEKS(c.ExecProvider)
	c.ExecProvider = nil
	c.Wrap(func(next http.RoundTripper) http.RoundTripper { return &eksTransport{next: next, auth: auth} })
	return c
}

type eksAuth struct {
	profile, region, name, id, role string
	err                             error
}

func parseEKS(p *api.ExecConfig) eksAuth {
	var a eksAuth
	tool := strings.TrimSuffix(strings.ToLower(filepath.Base(p.Command)), ".exe")
	if tool != "aws" {
		return eksAuth{err: fmt.Errorf("desktop does not support Kubernetes credential plugin %q", tool)}
	}
	for _, v := range p.Env {
		switch v.Name {
		case "AWS_PROFILE", "AWS_DEFAULT_PROFILE":
			a.profile = v.Value
		case "AWS_REGION", "AWS_DEFAULT_REGION":
			a.region = v.Value
		default:
			return eksAuth{err: fmt.Errorf("unsupported Kubernetes credential environment setting %q", v.Name)}
		}
	}
	a.err = a.parseArgs(p.Args)
	return a
}

func (a *eksAuth) parseArgs(args []string) error {
	f := pflag.NewFlagSet("eks", pflag.ContinueOnError)
	f.StringVar(&a.region, "region", a.region, "")
	f.StringVar(&a.profile, "profile", a.profile, "")
	f.StringVar(&a.name, "cluster-name", "", "")
	f.StringVar(&a.id, "cluster-id", "", "")
	f.StringVar(&a.role, "role-arn", "", "")
	f.StringVar(&a.role, "role", "", "")
	output := f.String("output", "json", "")
	if err := f.Parse(args); err != nil {
		return fmt.Errorf("unsupported EKS credential options: %w", err)
	}
	if f.NArg() != 2 || f.Arg(0) != "eks" || f.Arg(1) != "get-token" || *output != "json" || (a.name == "") == (a.id == "") {
		return fmt.Errorf("expected aws eks get-token with one cluster name or ID")
	}
	if a.id != "" {
		a.name = a.id
	}
	return nil
}

type eksTransport struct {
	next  http.RoundTripper
	auth  eksAuth
	mu    sync.Mutex
	token string
	until time.Time
}

func (t *eksTransport) WrappedRoundTripper() http.RoundTripper { return t.next }

func (t *eksTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	token, err := t.get(req.Context())
	if err != nil {
		return nil, err
	}
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+token)
	return t.next.RoundTrip(clone)
}

func (t *eksTransport) get(ctx context.Context) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if time.Now().Before(t.until) {
		return t.token, nil
	}
	if t.auth.err != nil {
		return "", t.auth.err
	}
	cfg, err := t.auth.load(ctx)
	if err != nil {
		return "", err
	}
	token, err := presignEKS(ctx, cfg, t.auth.name)
	if err != nil {
		return "", err
	}
	t.token = token
	t.until = time.Now().Add(13 * time.Minute)
	return token, nil
}

func (a eksAuth) load(ctx context.Context) (aws.Config, error) {
	var options []func(*config.LoadOptions) error
	if a.profile != "" {
		options = append(options, config.WithSharedConfigProfile(a.profile))
	}
	if a.region != "" {
		options = append(options, config.WithRegion(a.region))
	}
	cfg, err := config.LoadDefaultConfig(ctx, options...)
	if err != nil {
		return cfg, err
	}
	for _, source := range cfg.ConfigSources {
		if sc, ok := source.(config.SharedConfig); ok {
			for p := &sc; p != nil; p = p.Source {
				if p.CredentialProcess != "" {
					return cfg, fmt.Errorf("EKS profile %q requires an external credential process", p.Profile)
				}
			}
		}
	}
	if a.role != "" {
		cfg.Credentials = stscreds.NewAssumeRoleProvider(sts.NewFromConfig(cfg), a.role)
	}
	return cfg, nil
}

type eksSigner struct{ cluster string }

func (s eksSigner) PresignHTTP(ctx context.Context, creds aws.Credentials, req *http.Request, hash, service, region string, at time.Time, opts ...func(*v4.SignerOptions)) (string, http.Header, error) {
	req.Header.Set("X-K8s-Aws-Id", s.cluster)
	q := req.URL.Query()
	q.Set("X-Amz-Expires", "60")
	req.URL.RawQuery = q.Encode()
	return v4.NewSigner().PresignHTTP(ctx, creds, req, hash, service, region, at, opts...)
}

func presignEKS(ctx context.Context, cfg aws.Config, cluster string) (string, error) {
	client := sts.NewPresignClient(sts.NewFromConfig(cfg), func(o *sts.PresignOptions) { o.Presigner = eksSigner{cluster} })
	req, err := client.PresignGetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return "", err
	}
	return "k8s-aws-v1." + base64.RawURLEncoding.EncodeToString([]byte(req.URL)), nil
}
