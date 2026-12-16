package orchestrator

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	configpkg "github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/config/openrouter"
	"github.com/sophium/erun/erun-common/base/config/orchestratorrole"
	"github.com/sophium/erun/erun-common/base/model"
	"github.com/sophium/erun/erun-common/infra/cloud/providerconfig"
	"github.com/sophium/erun/erun-ui/internal/uimodel"
)

// envInfos keys env state by selectionKey, as the poller does, so the card and
// sidebar never disagree.
func envInfos(envs []configpkg.OrchestratorEnvConfig, envActivity map[string]EnvActivity, envUsage map[string]uimodel.UsageSnapshot) []EnvInfo {
	out := make([]EnvInfo, 0, len(envs))
	for _, env := range envs {
		info := EnvInfo{Tenant: env.Tenant, Environment: env.Environment, Directory: env.Directory, Role: env.Role}
		key := uimodel.SelectionKey(uimodel.Selection{Tenant: env.Tenant, Environment: env.Environment})
		if state, ok := envActivity[key]; ok {
			snapshot := state.Snapshot
			info.Activity = &snapshot
		}
		if reading, ok := envUsage[key]; ok {
			info.Usage = &reading
		}
		out = append(out, info)
	}
	return out
}

func tenantsFromEnvs(envs []configpkg.OrchestratorEnvConfig) []string {
	seen := make(map[string]struct{}, len(envs))
	out := make([]string, 0, len(envs))
	for _, env := range envs {
		if _, dup := seen[env.Tenant]; dup || strings.TrimSpace(env.Tenant) == "" {
			continue
		}
		seen[env.Tenant] = struct{}{}
		out = append(out, env.Tenant)
	}
	return out
}

// directoryPaths drops blank entries from a hand-edited config.
func directoryPaths(dirs []configpkg.OrchestratorDirectoryConfig) []string {
	out := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		if path := strings.TrimSpace(dir.Directory); path != "" {
			out = append(out, path)
		}
	}
	return out
}

func directoryInfos(dirs []configpkg.OrchestratorDirectoryConfig) []DirectoryInfo {
	out := make([]DirectoryInfo, 0, len(dirs))
	for _, dir := range dirs {
		if path := strings.TrimSpace(dir.Directory); path != "" {
			out = append(out, DirectoryInfo{Directory: path, Roles: append([]model.OrchestratorEnvRole{}, dir.Roles...)})
		}
	}
	return out
}

// orchestratorScopeMismatch reports whether the agent's wired env scope has
// drifted from config; only a restart fixes it.
func orchestratorScopeMismatch(wiredScope []string, configuredEnvs []configpkg.OrchestratorEnvConfig) bool {
	return !equalOrchestratorScope(normalizedOrchestratorScope(wiredScope), orchestratorScopeOf(configuredEnvs))
}

// normalizedOrchestratorScope makes an empty recorded scope compare equal to none.
func normalizedOrchestratorScope(scope []string) []string {
	out := make([]string, 0, len(scope))
	out = append(out, scope...)
	sort.Strings(out)
	return out
}

func equalOrchestratorScope(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

// orchestratorRolesChanged reports a Role change on a still-linked env. Roles
// wire no tools, so this is not a restart-required scope mismatch.
func orchestratorRolesChanged(wiredEnvs, configuredEnvs []configpkg.OrchestratorEnvConfig) bool {
	wiredRoles := make(map[string]model.OrchestratorEnvRole, len(wiredEnvs))
	for _, env := range wiredEnvs {
		wiredRoles[env.Tenant+"/"+env.Environment] = env.Role
	}
	for _, env := range configuredEnvs {
		if wired, ok := wiredRoles[env.Tenant+"/"+env.Environment]; ok && wired != env.Role {
			return true
		}
	}
	return false
}

// ListOrchestratorAliasChoices returns this host's erun platform aliases; the
// writer refuses any other alias, hence a picker.
func (s *Service) ListOrchestratorAliasChoices() ([]string, error) {
	return s.ConfiguredERunAliases()
}

// ListOrchestratorLaunchChoices reads the same catalog save validates against.
func (s *Service) ListOrchestratorLaunchChoices() (LaunchChoices, error) {
	catalog, err := openrouter.ResolveOpenRouterConfig(s.d.Store)
	if err != nil && !errors.Is(err, configpkg.ErrNotInitialized) {
		return LaunchChoices{}, fmt.Errorf("cannot read the gateway catalog from the ERun settings: %w", err)
	}
	return orchestratorLaunchChoicesFor(catalog), nil
}

// ConfiguredERunAliases is the single filter for erun platform aliases.
func (s *Service) ConfiguredERunAliases() ([]string, error) {
	providers, err := providerconfig.ListCloudProviders(s.d.Store)
	if err != nil {
		return nil, err
	}
	aliases := []string{}
	for _, provider := range providers {
		if provider.Provider == configpkg.CloudProviderERun {
			aliases = append(aliases, provider.Alias)
		}
	}
	return aliases, nil
}

// ListOrchestratorEnvCandidates lists every environment, ineligible ones disabled
// with a reason, plus each eligible env's host review directory.
func (s *Service) ListOrchestratorEnvCandidates() ([]EnvCandidate, error) {
	tenants, err := s.d.Store.ListTenantConfigs()
	if err != nil {
		return nil, err
	}
	out := []EnvCandidate{}
	for _, tenant := range tenants {
		envs, envErr := s.d.Store.ListEnvConfigs(tenant.Name)
		if envErr != nil {
			continue
		}
		for _, env := range envs {
			requiredRole := orchestratorrole.OrchestratorEnvRoleRequiredFor(env.ResolvedType())
			candidate := EnvCandidate{
				Tenant:          tenant.Name,
				Environment:     env.Name,
				EnvironmentType: env.ResolvedType(),
				// The role picker enforces the specific role once one is chosen.
				Eligible: orchestratableEnv(env, requiredRole),
			}
			if candidate.Eligible {
				candidate.DefaultDirectory, candidate.Mirrored = orchestratorReviewDirectory(tenant.Name, env)
				candidate.RequiredRole = requiredRole
			} else {
				candidate.IneligibleReason = orchestratorIneligibilityReason(env, requiredRole)
			}
			out = append(out, candidate)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Tenant != out[j].Tenant {
			return out[i].Tenant < out[j].Tenant
		}
		return out[i].Environment < out[j].Environment
	})
	return out, nil
}

// resolveEnvInputs takes the operator's mirror directory but derives a
// local-agent env's from its repository path; a runtime env has none.
func (s *Service) resolveEnvInputs(inputs []EnvInput) ([]configpkg.OrchestratorEnvConfig, error) {
	refs := make([]configpkg.OrchestratorEnvConfig, 0, len(inputs))
	for _, input := range inputs {
		tenant := strings.TrimSpace(input.Tenant)
		environment := strings.TrimSpace(input.Environment)
		if tenant == "" || environment == "" {
			continue
		}
		ref, err := s.resolveEnvInput(tenant, environment, input)
		if err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, nil
}

// resolveOrchestratorDirectories requires existing absolute directories and dedupes them.
func resolveOrchestratorDirectories(dirs []DirectoryInput) ([]configpkg.OrchestratorDirectoryConfig, error) {
	out := make([]configpkg.OrchestratorDirectoryConfig, 0, len(dirs))
	seen := make(map[string]bool, len(dirs))
	for _, dir := range dirs {
		path := strings.TrimSpace(dir.Directory)
		if path == "" {
			continue
		}
		if !filepath.IsAbs(path) {
			return nil, fmt.Errorf("orchestrator directory %q must be an absolute path", path)
		}
		clean := filepath.Clean(path)
		if seen[clean] {
			continue
		}
		info, statErr := os.Stat(clean)
		if statErr != nil || !info.IsDir() {
			return nil, fmt.Errorf("orchestrator directory %s is not a directory on this machine", clean)
		}
		roles, err := resolveOrchestratorDirectoryRoles(clean, dir.Roles)
		if err != nil {
			return nil, err
		}
		seen[clean] = true
		out = append(out, configpkg.OrchestratorDirectoryConfig{Directory: clean, Roles: roles})
	}
	return out, nil
}

// resolveOrchestratorDirectoryRoles refuses a role a directory cannot take and
// drops repeats, keeping the order the operator picked them in.
func resolveOrchestratorDirectoryRoles(dir string, roles []model.OrchestratorEnvRole) ([]model.OrchestratorEnvRole, error) {
	var out []model.OrchestratorEnvRole
	for _, role := range roles {
		if role == "" || slices.Contains(out, role) {
			continue
		}
		if !orchestratorrole.OrchestratorDirectoryRoleAllowed(role) {
			return nil, fmt.Errorf("orchestrator directory %s: role %q is not allowed; a directory takes the code or build role, since no pod stands behind it to operate", dir, role)
		}
		out = append(out, role)
	}
	return out, nil
}

// resolveOrchestratorScope requires at least one env or directory; directories alone suffice.
func (s *Service) resolveOrchestratorScope(envs []EnvInput, dirs []DirectoryInput) ([]configpkg.OrchestratorEnvConfig, []configpkg.OrchestratorDirectoryConfig, error) {
	refs, err := s.resolveEnvInputs(envs)
	if err != nil {
		return nil, nil, err
	}
	dirRefs, err := resolveOrchestratorDirectories(dirs)
	if err != nil {
		return nil, nil, err
	}
	if len(refs) == 0 && len(dirRefs) == 0 {
		return nil, nil, fmt.Errorf("an orchestrator must link at least one environment or name at least one directory")
	}
	return refs, dirRefs, nil
}

func (s *Service) resolveEnvInput(tenant, environment string, input EnvInput) (configpkg.OrchestratorEnvConfig, error) {
	env, _, err := s.d.Store.LoadEnvConfig(tenant, environment)
	if err != nil {
		return configpkg.OrchestratorEnvConfig{}, fmt.Errorf("load %s/%s: %w", tenant, environment, err)
	}
	if !input.Role.IsValid() {
		return configpkg.OrchestratorEnvConfig{}, fmt.Errorf("%s/%s: invalid role %q", tenant, environment, input.Role)
	}
	if !orchestratableEnv(env, input.Role) {
		return configpkg.OrchestratorEnvConfig{}, fmt.Errorf("%s/%s: %s", tenant, environment, orchestratorIneligibilityReason(env, input.Role))
	}
	derived, mirrored := orchestratorReviewDirectory(tenant, env)
	dir := derived
	if mirrored {
		if supplied := strings.TrimSpace(input.Directory); supplied != "" {
			dir = supplied
		}
	} else if dir == "" && env.ResolvedType() != configpkg.EnvironmentTypeRuntime {
		return configpkg.OrchestratorEnvConfig{}, fmt.Errorf("%s/%s has no repository path on this machine; set one before linking it to an orchestrator", tenant, environment)
	}
	return configpkg.OrchestratorEnvConfig{Tenant: tenant, Environment: environment, Directory: dir, Role: input.Role}, nil
}

// wireEnvironmentReview creates a remote-agent env's mirror and enables its
// sync. Local-agent and runtime envs need nothing: creating a missing worktree
// would hide a moved repository path.
func (s *Service) wireEnvironmentReview(ref configpkg.OrchestratorEnvConfig) error {
	env, _, err := s.d.Store.LoadEnvConfig(ref.Tenant, ref.Environment)
	if err != nil {
		return fmt.Errorf("load %s/%s: %w", ref.Tenant, ref.Environment, err)
	}
	if env.ResolvedType() == configpkg.EnvironmentTypeRuntime {
		return nil
	}
	if _, mirrored := orchestratorReviewDirectory(ref.Tenant, env); !mirrored {
		info, statErr := os.Stat(ref.Directory)
		if statErr != nil || !info.IsDir() {
			return fmt.Errorf("%s/%s has no worktree at %s; check its repository path before linking it to an orchestrator", ref.Tenant, ref.Environment, ref.Directory)
		}
		return nil
	}
	if err := os.MkdirAll(ref.Directory, 0o755); err != nil {
		return fmt.Errorf("create orchestrator directory %s: %w", ref.Directory, err)
	}
	env.SSHD.Enabled = true
	env.SSHD.WorkspaceSync.Enabled = true
	env.SSHD.WorkspaceSync.LocalPath = ref.Directory
	if err := s.d.Store.SaveEnvConfig(ref.Tenant, env); err != nil {
		return fmt.Errorf("enable workspace sync for %s/%s: %w", ref.Tenant, ref.Environment, err)
	}
	return nil
}

// linkOrchestratorEnvironments wires each review directory and ensures its MCP
// port-forward through the shared runtime ensure, so tools work without a manual `erun open`.
func (s *Service) linkOrchestratorEnvironments(refs []configpkg.OrchestratorEnvConfig) error {
	for _, ref := range refs {
		if err := s.wireEnvironmentReview(ref); err != nil {
			return err
		}
		// A host env has no runtime; ensuring one would raise a false warning.
		if s.orchestratorRefNamesHostEnv(ref) {
			continue
		}
		s.d.EnsureRuntimeOnce(uimodel.Selection{Tenant: ref.Tenant, Environment: ref.Environment})
	}
	return nil
}

// orchestratorRefNamesHostEnv answers false when the env config fails to load,
// so the ensure path surfaces that failure.
func (s *Service) orchestratorRefNamesHostEnv(ref configpkg.OrchestratorEnvConfig) bool {
	env, _, err := s.d.Store.LoadEnvConfig(ref.Tenant, ref.Environment)
	if err != nil {
		return false
	}
	return env.ResolvedType() == configpkg.EnvironmentTypeHost
}
