package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// Review new process launches explicitly, including ones behind desktop overrides.
// Inspect all OS variants even when the test only runs on one platform.
func TestDesktopLaunchSites(t *testing.T) {
	allowed := map[string]int{
		"buildinfo.go": 1, "darwin_login_env.go": 1,
		"internal/activity/deploy_orchestration.go": 1, "internal/activity/pin_version.go": 2,
		"internal/contribute/app_forward.go": 1, "internal/envops/host_path.go": 1,
		"internal/terminal/pty_unix.go": 1, "internal/terminal/session.go": 3,
		"orchestrator_codex_models.go": 1, "orchestrator_launch.go": 2,
	}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && !desktopSourceDir(path) {
			return fs.SkipDir
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		count, err := launchCount(path)
		if err != nil {
			return err
		}
		if count > allowed[filepath.ToSlash(path)] {
			t.Errorf("%s has %d process launch sites; use the desktop library path or document the explicit integration", path, count)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func launchCount(path string) (int, error) {
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		return 0, err
	}
	count := 0
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if pkg, ok := sel.X.(*ast.Ident); ok {
			switch pkg.Name + "." + sel.Sel.Name {
			case "exec.Command", "exec.CommandContext", "os.StartProcess", "syscall.Exec", "syscall.ForkExec", "windows.CreateProcess":
				count++
			}
		}
		return true
	})
	return count, nil
}

func desktopSourceDir(path string) bool {
	switch path {
	case ".", "internal", "headlessserver":
		return true
	}
	return strings.HasPrefix(filepath.ToSlash(path), "internal/")
}
