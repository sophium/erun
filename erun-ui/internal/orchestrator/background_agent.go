package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sophium/erun/erun-common/command/ai"
	orchcmd "github.com/sophium/erun/erun-common/command/orchestrator"
)

// A persisted orchestrator runs as a Claude background agent named after its id;
// the agent owns the conversation. It is looked up by exact name, then addressed by
// id, because `claude attach <name>` matches partially and cannot restart a stopped
// agent. Launch arguments are replayed verbatim, so changing them means recreating it.

// ClaudeAgent is one `claude agents --json` entry; PID is absent when stopped.
type ClaudeAgent struct {
	ID        string `json:"id"`
	PID       int    `json:"pid"`
	Cwd       string `json:"cwd"`
	Kind      string `json:"kind"`
	SessionID string `json:"sessionId"`
	Name      string `json:"name"`
}

func (agent ClaudeAgent) running() bool {
	return agent.PID > 0
}

// AgentCLI is the claude agent lifecycle; injectable so no test starts a real agent.
type AgentCLI interface {
	List() ([]ClaudeAgent, error)
	Create(dir string, args []string) (string, error)
	Stop(context.Context, string) error
	Remove(id string) error
}

// ParseClaudeAgents drops interactive sessions, which are never an orchestrator's agent.
func ParseClaudeAgents(data []byte) ([]ClaudeAgent, error) {
	var all []ClaudeAgent
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, fmt.Errorf("cannot read the Claude background agent list: %w", err)
	}
	out := make([]ClaudeAgent, 0, len(all))
	for _, agent := range all {
		if agent.Kind == "background" && strings.TrimSpace(agent.ID) != "" {
			out = append(out, agent)
		}
	}
	return out, nil
}

var claudeAgentCreatedPattern = regexp.MustCompile(`backgrounded\s*·\s*([0-9a-f]{6,})`)

// ErrWorkspaceUntrusted: only an interactive session can record folder trust.
var ErrWorkspaceUntrusted = errors.New("workspace not trusted")

// ParseClaudeAgentCreated reads the new agent's id; Claude may print service
// startup lines before it.
func ParseClaudeAgentCreated(output string, runErr error, dir string) (string, error) {
	if strings.Contains(output, "Workspace not trusted") {
		return "", fmt.Errorf("%w: Claude Code will not start a background agent in %s until that folder is trusted. "+
			"Run `claude` once in %s, accept the trust prompt, exit it, then open the orchestrator again",
			ErrWorkspaceUntrusted, dir, dir)
	}
	if match := claudeAgentCreatedPattern.FindStringSubmatch(output); match != nil {
		return match[1], nil
	}
	detail := strings.TrimSpace(output)
	if runErr != nil {
		return "", fmt.Errorf("cannot start the Claude background agent: %w: %s", runErr, detail)
	}
	return "", fmt.Errorf("cannot start the Claude background agent: claude --bg did not name the agent it started: %s", detail)
}

func findOrchestratorAgents(agents []ClaudeAgent, id string) []ClaudeAgent {
	var out []ClaudeAgent
	for _, agent := range agents {
		if agent.Name == id {
			out = append(out, agent)
		}
	}
	return out
}

type orchestratorAgentSpec struct {
	id            string
	dir           string
	settingsPath  string
	mcpConfigPath string
	effortFlags   []string
}

// resume names the conversation a recreated agent continues; "" for a new agent.
func (spec orchestratorAgentSpec) args(resume string) []string {
	args := []string{"--bg", "-n", spec.id, "--settings", spec.settingsPath, "--mcp-config", spec.mcpConfigPath}
	args = append(args, spec.effortFlags...)
	args = append(args, strings.Fields(NoAskFlag)...)
	if resume != "" {
		args = append(args, "--resume", resume)
	}
	return args
}

// fingerprint covers what Claude replays on restart and only recreation changes.
func (spec orchestratorAgentSpec) fingerprint() string {
	return filepath.Clean(spec.dir) + "\x00" + strings.Join(spec.args(""), "\x00")
}

// orchestratorAgentRecord lets erun recognise an agent of the same name made by
// someone else.
type orchestratorAgentRecord struct {
	AgentID     string                     `json:"agentId"`
	Fingerprint string                     `json:"fingerprint"`
	Scope       []string                   `json:"scope,omitempty"`
	Launched    orchestratorResolvedLaunch `json:"launched"`
}

func orchestratorAgentRecordPath(id string) string {
	return filepath.Join(orchestratorStateDir(), "orchestrator-agents", sanitizeOrchestratorFileID(id)+".json")
}

func orchestratorAgentSettingsPath(id string) string {
	return filepath.Join(orchestratorStateDir(), "orchestrator-settings-"+sanitizeOrchestratorFileID(id)+".json")
}

func orchestratorStateDir() string {
	configDir, err := os.UserConfigDir()
	if err != nil {
		configDir = os.TempDir()
	}
	return filepath.Join(configDir, "ERun")
}

func readOrchestratorAgentRecord(id string) (orchestratorAgentRecord, bool) {
	data, err := os.ReadFile(orchestratorAgentRecordPath(id))
	if err != nil {
		return orchestratorAgentRecord{}, false
	}
	var record orchestratorAgentRecord
	if json.Unmarshal(data, &record) != nil || strings.TrimSpace(record.AgentID) == "" {
		return orchestratorAgentRecord{}, false
	}
	return record, true
}

func writeOrchestratorAgentRecord(id string, record orchestratorAgentRecord) error {
	path := orchestratorAgentRecordPath(id)
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func removeOrchestratorAgentFiles(id string) {
	for _, path := range []string{orchestratorAgentRecordPath(id), orchestratorAgentSettingsPath(id)} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "erun: remove %s: %v\n", path, err)
		}
	}
}

// writeOrchestratorAgentSettings writes a private file: it may carry the gateway credential.
func writeOrchestratorAgentSettings(path string, launch orchcmd.OrchestratorLaunch, env []string) error {
	settings, _ := ai.ClaudeBackgroundEffort(launch.Effort)
	settings["model"] = launch.Model
	values := map[string]string{}
	for _, entry := range env {
		key, value, ok := strings.Cut(entry, "=")
		if ok && key != "" {
			values[key] = value
		}
	}
	settings["env"] = values
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// writeEmptyOrchestratorMCPConfig keeps the launch arguments stable and drops tools
// from a previous wiring.
func writeEmptyOrchestratorMCPConfig(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte("{\n  \"mcpServers\": {}\n}\n"), 0o600)
}

type orchestratorAgentLaunch struct {
	agentID  string
	scope    []string
	launched orchestratorResolvedLaunch
}

type orchestratorAgentRequest struct {
	spec     orchestratorAgentSpec
	scope    []string
	launched orchestratorResolvedLaunch
	restart  bool
}

func (s *Service) agentsForLaunch() ([]ClaudeAgent, error) {
	cli := s.d.ClaudeAgents()
	// Both --bg and attaching a stopped worker can start the supervisor.
	// Keep preparation off the read-only activity polling and shutdown paths.
	if host, ok := cli.(interface{ PrepareSupervisor(context.Context) error }); ok {
		if err := host.PrepareSupervisor(s.d.Context()); err != nil {
			return nil, err
		}
	}
	return cli.List()
}

func (s *Service) ensureOrchestratorAgent(req orchestratorAgentRequest) (orchestratorAgentLaunch, error) {
	id := req.spec.id
	agents, err := s.agentsForLaunch()
	if err != nil {
		return orchestratorAgentLaunch{}, err
	}
	matches := findOrchestratorAgents(agents, id)
	switch len(matches) {
	case 0:
		return s.createOrchestratorAgent(req, orchestratorLegacyConversation(s.d.OpenPath(), id))
	case 1:
	default:
		return orchestratorAgentLaunch{}, orchestratorDuplicateAgentsError(id, matches)
	}
	agent := matches[0]
	record, recorded := readOrchestratorAgentRecord(id)
	if !recorded || record.AgentID != agent.ID || record.Fingerprint != req.spec.fingerprint() {
		reason := "it was not started by erun"
		if recorded && record.AgentID == agent.ID {
			reason = "its launch arguments changed (for example its effort moved to or from max), and a background agent only reads those when it is created"
		}
		return s.recreateOrchestratorAgent(req, agent, reason)
	}
	return s.attachableOrchestratorAgent(req, agent, record)
}

// An agent that never ran a turn has no transcript, and resuming one that is
// not on disk fails, so it is recreated on a new conversation instead.
func (s *Service) recreateOrchestratorAgent(req orchestratorAgentRequest, agent ClaudeAgent, reason string) (orchestratorAgentLaunch, error) {
	resume := agent.SessionID
	if !claudeConversationExists(resume) {
		resume = ""
	}
	s.emitOrchestratorNotification("warning", req.spec.id, orchestratorAgentRecreatedNotice(req.spec.id, agent, reason, resume != ""), "")
	if err := s.removeOrchestratorAgent(agent); err != nil {
		return orchestratorAgentLaunch{}, err
	}
	return s.createOrchestratorAgent(req, resume)
}

// attachableOrchestratorAgent: a running agent keeps the scope and launch it last
// started on; a stopped one starts on the settings just written.
func (s *Service) attachableOrchestratorAgent(req orchestratorAgentRequest, agent ClaudeAgent, record orchestratorAgentRecord) (orchestratorAgentLaunch, error) {
	if agent.running() && req.restart {
		if err := s.d.ClaudeAgents().Stop(s.d.Context(), agent.ID); err != nil {
			return orchestratorAgentLaunch{}, err
		}
		agent.PID = 0
	}
	if agent.running() {
		return orchestratorAgentLaunch{agentID: agent.ID, scope: record.Scope, launched: record.Launched}, nil
	}
	// `claude attach` restarts a stopped agent by resuming its conversation.
	if !claudeConversationExists(agent.SessionID) {
		return s.recreateOrchestratorAgent(req, agent, "it is stopped and its conversation is not on disk, so it cannot be resumed")
	}
	record.Scope, record.Launched = req.scope, req.launched
	if err := writeOrchestratorAgentRecord(req.spec.id, record); err != nil {
		return orchestratorAgentLaunch{}, err
	}
	return orchestratorAgentLaunch{agentID: agent.ID, scope: req.scope, launched: req.launched}, nil
}

func (s *Service) createOrchestratorAgent(req orchestratorAgentRequest, resume string) (orchestratorAgentLaunch, error) {
	agentID, err := s.d.ClaudeAgents().Create(req.spec.dir, req.spec.args(resume))
	if err != nil {
		return orchestratorAgentLaunch{}, err
	}
	record := orchestratorAgentRecord{AgentID: agentID, Fingerprint: req.spec.fingerprint(), Scope: req.scope, Launched: req.launched}
	if err := writeOrchestratorAgentRecord(req.spec.id, record); err != nil {
		return orchestratorAgentLaunch{}, err
	}
	return orchestratorAgentLaunch{agentID: agentID, scope: req.scope, launched: req.launched}, nil
}

// The transcript survives deletion, which lets a recreated agent resume it.
func (s *Service) removeOrchestratorAgent(agent ClaudeAgent) error {
	if agent.running() {
		if err := s.d.ClaudeAgents().Stop(s.d.Context(), agent.ID); err != nil {
			return err
		}
	}
	return s.d.ClaudeAgents().Remove(agent.ID)
}

func (s *Service) stopOrchestratorAgent(id string) error {
	agents, err := s.d.ClaudeAgents().List()
	if err != nil {
		return err
	}
	for _, agent := range findOrchestratorAgents(agents, id) {
		if agent.running() {
			if err := s.d.ClaudeAgents().Stop(s.d.Context(), agent.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) deleteOrchestratorAgent(id string) error {
	agents, err := s.d.ClaudeAgents().List()
	if err != nil {
		return err
	}
	for _, agent := range findOrchestratorAgents(agents, id) {
		if err := s.removeOrchestratorAgent(agent); err != nil {
			return err
		}
	}
	removeOrchestratorAgentFiles(id)
	return nil
}

func orchestratorDuplicateAgentsError(id string, matches []ClaudeAgent) error {
	ids := make([]string, 0, len(matches))
	for _, agent := range matches {
		ids = append(ids, agent.ID)
	}
	return fmt.Errorf("%d Claude background agents are named %q (%s), so erun cannot tell which one is this orchestrator. "+
		"Remove the ones that are not with `claude rm <id>`, then open it again",
		len(matches), id, strings.Join(ids, ", "))
}

func orchestratorAgentRecreatedNotice(id string, agent ClaudeAgent, reason string, continues bool) string {
	outcome := "It continues the same conversation."
	if !continues {
		outcome = "It had no saved conversation, so it starts a new one."
	}
	return fmt.Sprintf("Recreating the Claude background agent for %s (%s): %s. %s", id, agent.ID, reason, outcome)
}
