package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestDesktopShellImportIsOptIn(t *testing.T) {
	dir := t.TempDir()
	shell := filepath.Join(dir, "shell")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\necho AWS_PROFILE=from-shell\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", shell)
	t.Setenv("AWS_PROFILE", "inherited")
	t.Setenv("ERUN_IMPORT_LOGIN_SHELL", "")
	t.Setenv("PATH", dir)
	loginEnvOnce = sync.Once{}
	t.Cleanup(func() { loginEnvOnce = sync.Once{} })
	importLoginShellEnv()
	if os.Getenv("AWS_PROFILE") != "inherited" || !strings.HasPrefix(os.Getenv("PATH"), dir) {
		t.Fatal("default startup replaced inherited environment")
	}
	t.Setenv("ERUN_IMPORT_LOGIN_SHELL", "1")
	loginEnvOnce = sync.Once{}
	importLoginShellEnv()
	if os.Getenv("AWS_PROFILE") != "from-shell" {
		t.Fatal("explicit shell import failed")
	}
}
