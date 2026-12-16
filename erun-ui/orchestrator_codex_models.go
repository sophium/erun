package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/sophium/erun/erun-common/base/config"
	"github.com/sophium/erun/erun-common/base/core"
)

// Read only when the Codex form is visible. The CLI owns authentication,
// catalog refresh and the visibility of individual models.
func (a *App) ListCodexModels() ([]string, error) {
	return listCodexModels(a.context())
}

func listCodexModels(parent context.Context) ([]string, error) {
	exe, err := exec.LookPath("codex")
	if err != nil {
		return nil, fmt.Errorf("install Codex CLI on PATH to list models, or enter a model ID manually")
	}
	exe, args, err := codexExecutable(exe, []string{"debug", "models"})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	core.HideConsoleWindow(cmd)
	cmd.WaitDelay = time.Second
	data, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("the Codex model request timed out. Retry or enter a model ID manually")
	}
	if err != nil {
		return nil, fmt.Errorf("could not list models. Check that codex debug models works on this computer, then retry")
	}
	return visibleCodexModels(data)
}

func visibleCodexModels(data []byte) ([]string, error) {
	var catalog struct {
		Models []struct {
			Slug       string `json:"slug"`
			Visibility string `json:"visibility"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &catalog); err != nil {
		return nil, fmt.Errorf("unexpected Codex catalog format. Check your Codex CLI version and retry")
	}
	seen := map[string]bool{}
	models := []string{}
	for _, model := range catalog.Models {
		id := strings.TrimSpace(model.Slug)
		if model.Visibility != "list" || seen[id] || strings.EqualFold(id, "default") || !config.ClaudeModelTokenPattern.MatchString(id) {
			continue
		}
		seen[id] = true
		models = append(models, id)
	}
	if len(models) == 0 {
		return nil, fmt.Errorf("no models listed by Codex. Check your sign-in with codex login status and retry")
	}
	return models, nil
}
