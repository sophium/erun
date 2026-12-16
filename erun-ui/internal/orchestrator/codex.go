package orchestrator

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	orchcmd "github.com/sophium/erun/erun-common/command/orchestrator"
	"github.com/sophium/erun/erun-common/command/podruntime"
)

// Codex scopes resume --last to the working directory. Never use the shared
// mirror root or --all: either would let different orchestrators share a thread.
func codexWorkspaceRoot(id string) (string, error) {
	if !filepath.IsLocal(id) || filepath.Base(id) != id || id == "." || strings.ContainsAny(id, "/\\") {
		return "", fmt.Errorf("invalid Codex orchestrator id %q", id)
	}
	return filepath.Join(orchestratorsRoot(), ".codex-sessions", id), nil
}

// Codex remembers paths even after a directory moves. A new definition with
// a recycled id therefore needs a fresh leaf directory.
func codexWorkspace(id string) (string, error) {
	root, err := codexWorkspaceRoot(id)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", err
	}
	var dir string
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "session-") {
			continue
		}
		if dir != "" {
			return "", fmt.Errorf("multiple Codex workspaces under %s: move the extra session directory aside before reopening", root)
		}
		dir = filepath.Join(root, entry.Name())
	}
	if dir != "" {
		return dir, nil
	}
	return os.MkdirTemp(root, "session-")
}

// Keep user files and history, but detach the directory from a reusable id.
func retireCodexWorkspace(id string) error {
	dir, err := codexWorkspaceRoot(id)
	if err != nil {
		return err
	}
	if _, err = os.Stat(dir); os.IsNotExist(err) {
		return nil
	}
	return os.Rename(dir, fmt.Sprintf("%s.retired-%d", dir, time.Now().UnixNano()))
}

func (s *Service) prepareCodexWorkspace(id string) (string, error) {
	dir, err := codexWorkspace(id)
	if err != nil {
		return "", err
	}
	local := filepath.Join(dir, ".codex")
	if err = os.MkdirAll(local, 0o700); err != nil {
		return "", err
	}
	root := orchestratorsRoot()
	s.seedOrchestratorIdentity(root, id)
	role, err := os.ReadFile(filepath.Join(root, "CLAUDE."+id+".md"))
	if err != nil {
		return "", err
	}
	guidance := orchestratorClaudeMd + "\n\nYour orchestrator id is " + id + ". Resolve mirror paths against " + root + ".\n\n" + string(role)
	if err = os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(guidance), 0o600); err != nil {
		return "", err
	}
	skills, err := hostSkillsSource(s.d.SkillsSource())
	if err == nil {
		_, err = podruntime.InstallOrRefreshSkills(skills, filepath.Join(dir, ".agents", "skills"))
	}
	if err != nil {
		s.emitAppNotification("warning", "Codex skills unavailable. Set ERUN_SKILLS_DIR and restart this orchestrator. "+err.Error())
	}
	if err = installCodexAgents(local, s.d.AgentsSource()); err != nil {
		s.emitAppNotification("warning", "Codex roles unavailable. Check the erun agent sources and restart. "+err.Error())
	}
	if err = writeCodexHooks(filepath.Join(local, "hooks.json"), id); err != nil {
		return "", err
	}
	return dir, nil
}

func writeCodexHooks(path, id string) error {
	config := map[string]any{}
	data, err := os.ReadFile(path)
	if err == nil {
		if err = json.Unmarshal(data, &config); err != nil || config == nil {
			return fmt.Errorf("invalid Codex hooks file %s", path)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	hooks, ok := config["hooks"].(map[string]any)
	if !ok {
		if config["hooks"] != nil {
			return fmt.Errorf("expected hooks object in %s", path)
		}
		hooks = map[string]any{}
	}
	busy, idle := orchestratorActivityHookBlock(true, id), orchestratorActivityHookBlock(false, id)
	for event, block := range map[string][]any{"UserPromptSubmit": busy, "PreToolUse": busy, "PostToolUse": busy, "Stop": idle} {
		hooks[event] = mergeOrchestratorHookBlocks(hooks[event], block, isOrchestratorActivityHookBlock)
	}
	config["hooks"] = hooks
	data, err = json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

func installCodexAgents(local, stamped string) error {
	src, err := hostAgentsSource(stamped)
	if err != nil {
		return err
	}
	dest := filepath.Join(local, "agents")
	if err = os.MkdirAll(dest, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		if err := installCodexAgent(src, dest, entry.Name()); err != nil {
			return err
		}
	}
	return nil
}

func installCodexAgent(src, dest, file string) error {
	data, err := os.ReadFile(filepath.Join(src, file))
	if err != nil {
		return err
	}
	header, body, ok := strings.Cut(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n---\n")
	_, description, found := strings.Cut(header, "\ndescription: ")
	if !ok || !found {
		return fmt.Errorf("missing role description in %s", file)
	}
	name := strings.TrimSuffix(file, ".md")
	content := "name = " + tomlString(name) + "\ndescription = " + tomlString(strings.Split(description, "\n")[0]) + "\ndeveloper_instructions = " + tomlString(body) + "\n"
	return podruntime.InstallRenderedAgent(filepath.Join(dest, name+".toml"), []byte(content))
}

func tomlString(value string) string {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(data)
}

// CodexArgs supplies per-launch stdio proxies without editing the user's config.
func CodexArgs(launch orchcmd.OrchestratorLaunch, path string) ([]string, error) {
	// Keep history in xterm so wheel and trackpad scrolling work in the desktop pane.
	args := []string{"resume", "--last", "--no-alt-screen"}
	if launch.Model != "" {
		args = append(args, "--model", launch.Model)
	}
	if launch.Effort != "" {
		args = append(args, "-c", "model_reasoning_effort="+tomlString(launch.Effort))
	}
	if path == "" {
		return args, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var config orchestratorMCPConfig
	if err = json.Unmarshal(data, &config); err != nil {
		return nil, err
	}
	return appendCodexServers(args, config)
}

func appendCodexServers(args []string, config orchestratorMCPConfig) ([]string, error) {
	names := make([]string, 0, len(config.MCPServers))
	for name := range config.MCPServers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		server := config.MCPServers[name]
		if strings.ContainsAny(name, ".=\n") || name == "" || server.Command == "" {
			return nil, fmt.Errorf("invalid Codex MCP server %q", name)
		}
		argv, err := json.Marshal(server.Args)
		if err != nil {
			return nil, err
		}
		args = append(args, "-c", "mcp_servers."+name+"={command="+tomlString(server.Command)+",args="+string(argv)+",tool_timeout_sec=600}")
	}
	return args, nil
}
