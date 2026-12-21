package activity

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-ui/internal/uimodel"
)

func TestPinRepoCheckoutStatusResolvesForALocalWorktree(t *testing.T) {
	app := newTestService(Deps{
		Store: fakeStore{
			envs: map[string]config.EnvConfig{
				"team/dev": {Name: "dev", Type: config.EnvironmentTypeLocalAgent, LocalRepoPath: t.TempDir()},
			},
		},
	})
	status, err := app.PinRepoCheckoutStatus(uimodel.Selection{Tenant: "team", Environment: "dev"})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !status.Resolvable {
		t.Fatalf("expected resolvable, got %+v", status)
	}
}

// A sourceless runtime env resolves through a sibling's checkout of the shared repo.
func TestPinRepoCheckoutStatusResolvesFromASiblingsCheckout(t *testing.T) {
	checkout := t.TempDir()
	app := newTestService(Deps{
		Store: fakeStore{
			envs: map[string]config.EnvConfig{
				"frs/dev":  {Name: "dev", Type: config.EnvironmentTypeLocalAgent, LocalRepoPath: checkout},
				"frs/prod": {Name: "prod", Type: config.EnvironmentTypeRuntime},
			},
		},
	})
	status, err := app.PinRepoCheckoutStatus(uimodel.Selection{Tenant: "frs", Environment: "prod"})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !status.Resolvable {
		t.Fatalf("expected resolvable via the sibling checkout, got %+v", status)
	}
}

func TestPinRepoCheckoutStatusRefusesASourcelessEnvWithNoTenantCheckout(t *testing.T) {
	app := newTestService(Deps{
		Store: fakeStore{
			envs: map[string]config.EnvConfig{
				"frs/prod": {Name: "prod", Type: config.EnvironmentTypeRuntime},
			},
		},
	})
	status, err := app.PinRepoCheckoutStatus(uimodel.Selection{Tenant: "frs", Environment: "prod"})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.Resolvable {
		t.Fatal("expected not resolvable")
	}
	if status.Reason == "" {
		t.Fatal("expected a reason naming the problem")
	}
}

func TestPinOperationsWithoutCLI(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("ERUN_APP_CLI", "")
	selection := uimodel.Selection{Tenant: "team", Environment: "dev"}
	var calls []string
	service := newTestService(Deps{
		Context:        context.Background,
		ResolveCLIPath: func() string { t.Fatal("unexpected CLI resolution"); return "" },
		ResolvePinVersions: func(context.Context) (model.RuntimeRegistryVersions, error) {
			return model.RuntimeRegistryVersions{Tags: []string{"v1"}}, nil
		},
		RunPin: func(_ context.Context, s uimodel.Selection, target string, preview, revert bool) (model.PinPlan, error) {
			calls = append(calls, fmt.Sprintf("%s/%s %s %t %t", s.Tenant, s.Environment, target, preview, revert))
			return model.PinPlan{Target: "v1"}, nil
		},
	})
	if tags, err := service.ListPinnableVersions(selection); err != nil || len(tags) != 1 || tags[0] != "v1" {
		t.Fatal(tags, err)
	}
	if p, err := service.PreviewPinVersion(selection, " v1 "); err != nil || p.Target != "v1" {
		t.Fatal(p, err)
	}
	if _, err := service.ApplyPinVersion(selection, "v1"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RevertPinVersion(selection); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(calls, []string{"team/dev v1 true false", "team/dev v1 false false", "team/dev  false true"}) {
		t.Fatal(calls)
	}
}
