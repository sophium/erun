package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	orchcmd "github.com/sophium/erun/erun-common/command/orchestrator"
)

func TestCodexLaunchPreservesTerminalScrollback(t *testing.T) {
	args, err := CodexArgs(orchcmd.OrchestratorLaunch{}, "")
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(args, "--no-alt-screen") {
		t.Fatalf("inline mode scrolls the Codex prompt away: %v", args)
	}
}

func TestCodexRestartResumesOnlyItsOwnWorkspace(t *testing.T) {
	app := orchestratorTestApp(t)
	defer app.shutdown(context.Background())
	app.d.ClaudeAgents = func() AgentCLI { t.Fatal("Codex used Claude"); return nil }
	var dirs []string
	app.deps.startTerminal = func(p StartParams) (PTY, error) {
		dirs = append(dirs, p.Dir)
		if !slices.Equal(p.Args, []string{"resume", "--last", "--model", "example", "-c", "model_reasoning_effort=\"high\""}) || strings.Contains(strings.Join(p.Env, " "), "CLAUDE_CODE") {
			t.Fatalf("unexpected launch: %+v", p)
		}
		return newStubTerminalSession(), nil
	}
	app.deps.resolveOrchestratorLaunch = testCodexResolver(t)
	for _, name := range []string{"first", "second"} {
		info, err := app.CreateOrchestrator(name, nil, dirInputs(t.TempDir()), "", LaunchInput{Provider: "codex", Model: "example", Effort: "high"})
		mustNoErr(t, err, "create")
		started, err := app.StartOrchestrator(info.ID, 80, 24)
		mustNoErr(t, err, "start")
		if started.Provider != "codex" {
			t.Fatal("provider lost")
		}
		data, err := os.ReadFile(filepath.Join(dirs[len(dirs)-1], "AGENTS.md"))
		mustNoErr(t, err, "guidance")
		if !strings.Contains(string(data), "Your orchestrator id is "+info.ID+".") {
			t.Fatal("missing identity")
		}
		_, err = app.RestartOrchestrator(info.ID, 80, 24)
		mustNoErr(t, err, "restart")
		mustNoErr(t, app.StopOrchestrator(info.ID), "stop")
		mustNoErr(t, app.DeleteOrchestrator(info.ID), "delete")
	}
	if len(dirs) != 4 || dirs[0] != dirs[1] || dirs[2] != dirs[3] || dirs[0] == dirs[2] {
		t.Fatalf("workspace isolation failed: %v", dirs)
	}
}

func TestCodexMCPArgsKeepProxyArgumentsSeparate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.json")
	mustNoErr(t, os.WriteFile(path, []byte(`{"mcpServers":{"tenant-dev":{"command":"/path with spaces/erun","args":["mcp","proxy","a\"b"]}}}`), 0o600), "write proxy")
	args, err := CodexArgs(orchcmd.OrchestratorLaunch{Provider: "codex"}, path)
	mustNoErr(t, err, "resolve proxy")
	if len(args) != 4 || args[2] != "-c" || args[3] != `mcp_servers.tenant-dev={command="/path with spaces/erun",args=["mcp","proxy","a\"b"],tool_timeout_sec=600}` {
		t.Fatalf("unexpected arguments: %q", args)
	}
}

func testCodexResolver(t *testing.T) func(orchcmd.OrchestratorLaunch, string, string, string) (string, []string, error) {
	return func(l orchcmd.OrchestratorLaunch, agent, prompt, path string) (string, []string, error) {
		if agent != "" || l.Provider != "codex" || l.Gateway != nil {
			t.Fatalf("unexpected launch: %+v", l)
		}
		args, err := CodexArgs(l, path)
		return "codex", args, err
	}
}

func TestCodexRecreatedDefinitionCannotResumeDeletedThread(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	first, err := codexWorkspace("review")
	mustNoErr(t, err, "create")
	mustNoErr(t, retireCodexWorkspace("review"), "retire")
	second, err := codexWorkspace("review")
	mustNoErr(t, err, "recreate")
	if first == second {
		t.Fatal("reused a path that Codex associates with an old conversation")
	}
}

func TestCodexAgentRefreshKeepsOperatorEdits(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	role := filepath.Join(dst, "review.toml")
	for _, body := range []string{"initial", "updated", "third"} {
		mustNoErr(t, os.WriteFile(filepath.Join(src, "review.md"), []byte("---\nname: review\ndescription: Check work\n---\n"+body), 0o600), "source")
		mustNoErr(t, installCodexAgent(src, dst, "review.md"), "install")
		data, err := os.ReadFile(role)
		mustNoErr(t, err, "read")
		expected := "name = \"review\"\ndescription = \"Check work\"\ndeveloper_instructions = \"" + body + "\"\n"
		if body == "third" {
			expected = "operator edit"
		}
		if string(data) != expected {
			t.Fatalf("installed %q, want %q", data, expected)
		}
		if body == "updated" {
			mustNoErr(t, os.WriteFile(role, []byte("operator edit"), 0o600), "edit")
		}
	}
}

func TestCodexActivityHookUsesWorkspaceIdentity(t *testing.T) {
	for _, busy := range []bool{true, false} {
		command := hookCommandText(t, orchestratorActivityHookBlock(busy, "agent-one"))
		if !strings.Contains(command, `const id="agent-one";`) || !orchestratorHookCommandIsPortable(command) {
			t.Fatalf("expected a portable hook bound to the workspace: %s", command)
		}
	}
}

func TestCodexResumeWaitsForPreviousDesktop(t *testing.T) {
	app := orchestratorTestApp(t)
	defer app.shutdown(context.Background())
	app.deps.resolveOrchestratorLaunch = testCodexResolver(t)
	launch := orchestratorPTYLaunch{dir: t.TempDir(), launch: orchcmd.OrchestratorLaunch{Provider: "codex"}}
	starts := 0
	app.deps.startTerminal = func(p StartParams) (PTY, error) {
		starts++
		if !slices.Equal(p.Args, []string{"resume", "--last"}) {
			t.Fatalf("resume changed: %q", p.Args)
		}
		return newStubTerminalSession(), nil
	}
	first, err := app.startOrchestratorPTY(launch, "")
	mustNoErr(t, err, "first desktop")
	defer func() { _ = first.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	app.ctx = ctx
	if second, err := app.startOrchestratorPTY(launch, ""); err == nil || starts != 1 || ctx.Err() == nil {
		t.Fatalf("competing resume started before previous desktop closed: %v, %v, starts=%d", second, err, starts)
	}
	app.ctx = context.Background()
	mustNoErr(t, first.Close(), "close old desktop")
	second, err := app.startOrchestratorPTY(launch, "")
	mustNoErr(t, err, "resume after handoff")
	mustNoErr(t, second.Wait(), "normal exit")
	third, err := app.startOrchestratorPTY(launch, "")
	mustNoErr(t, err, "resume after normal exit")
	mustNoErr(t, third.Close(), "close")
}

func TestCodexHandoffRetriesUntilExitAndReleasesOnStartFailure(t *testing.T) {
	app := orchestratorTestApp(t)
	defer app.shutdown(context.Background())
	app.deps.resolveOrchestratorLaunch = testCodexResolver(t)
	launch := orchestratorPTYLaunch{dir: t.TempDir(), launch: orchcmd.OrchestratorLaunch{Provider: "codex"}}
	app.deps.startTerminal = func(StartParams) (PTY, error) { return nil, os.ErrPermission }
	if _, err := app.startOrchestratorPTY(launch, ""); err == nil {
		t.Fatal("expected start failure")
	}
	app.deps.startTerminal = func(StartParams) (PTY, error) { return newStubTerminalSession(), nil }
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	app.ctx = ctx
	first, err := app.startOrchestratorPTY(launch, "")
	mustNoErr(t, err, "retry failed start")
	other := launch
	other.dir = t.TempDir()
	independent, err := app.startOrchestratorPTY(other, "")
	mustNoErr(t, err, "unrelated workspace")
	mustNoErr(t, independent.Close(), "close independent session")
	done := make(chan error, 1)
	time.AfterFunc(150*time.Millisecond, func() { done <- first.Close() })
	second, err := app.startOrchestratorPTY(launch, "")
	mustNoErr(t, err, "resume during shutdown")
	mustNoErr(t, <-done, "close first")
	mustNoErr(t, second.Close(), "close resumed session")
}
