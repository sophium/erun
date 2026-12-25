package core

import "testing"

func TestDesktopBlocksImplicitUtilityFallback(t *testing.T) {
	old := desktopPolicy.Swap(true)
	defer desktopPolicy.Store(old)
	t.Setenv("ERUN_GIT_BIN", "")
	for _, cmd := range []struct {
		name string
		args []string
	}{{"git", []string{"-C", "repo", "rev-parse", "HEAD"}}, {"ssh", nil}, {"gh", nil}, {"ioreg", nil}} {
		if CommandContext(t.Context(), cmd.name, cmd.args...).Err == nil {
			t.Fatalf("allowed %s", cmd.name)
		}
	}
	t.Setenv("ERUN_GIT_BIN", "/custom/git")
	if c := Command("git", "rev-parse", "HEAD"); c.Err != nil || c.Path != "/custom/git" {
		t.Fatalf("override rejected %v", c.Err)
	}
}
