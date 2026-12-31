package harnessexec

import (
	"os"
	"sync"
)

// Helpers compiled with sync.Once outlive the first test that calls them.
// Keep their directories until all tests and their cleanup functions finish.
var suiteFiles tempFiles

type tempFiles struct {
	mu   sync.Mutex
	root string
}

// SuiteTempDir registers only directories created by the harness. Caller-owned
// output such as an explicit GOCOVERDIR never enters the cleanup list.
func SuiteTempDir(pattern string) (string, error) {
	return suiteFiles.create(pattern)
}

func (f *tempFiles) create(pattern string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.root == "" {
		root, err := os.MkdirTemp("", "erun-integration-suite-")
		if err != nil {
			return "", err
		}
		f.root = root
	}
	return os.MkdirTemp(f.root, pattern)
}

// CleanupSuite removes shared helpers after the last child exits.
func CleanupSuite() error { return suiteFiles.cleanup() }

func (f *tempFiles) cleanup() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.root == "" {
		return nil
	}
	err := os.RemoveAll(f.root)
	f.root = ""
	return err
}
