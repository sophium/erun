package commandtrace

import (
	"strings"
	"testing"
)

func TestPreviewRedactsProgramsAndSecrets(t *testing.T) {
	for _, args := range [][]string{
		{"fetch", "https://user:private-data@example.org/project?key=private-data"},
		{"-c", "http.extraHeader=Authorization: Bearer private-data"},
		{"--token", "private-data", "get", "pods"},
		{"--password=private-data"},
		{"exec", "-c", "devops", "--", "/bin/sh", "-lc", "echo private-data", "private-data"},
	} {
		line := preview("", "kubectl", args)
		if strings.Contains(line, "private-data") || !strings.Contains(line, "redacted") || !strings.Contains(line, "kubectl") {
			t.Fatal(line)
		}
	}
}
