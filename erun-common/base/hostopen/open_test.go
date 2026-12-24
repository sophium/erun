package hostopen

import (
	"strings"
	"testing"
)

func TestBrowserRejectsNonWebTargetsAndHonorsOverrides(t *testing.T) {
	t.Setenv("ERUN_OPEN_BIN", "test-opener")
	if handled, err := Browser("open", "https://example.test/authorize?state=private"); handled || err != nil {
		t.Fatal(handled, err)
	}
	for _, raw := range []string{"file:///etc/hosts", "mailto:user@example.test", "https://?state=private"} {
		if handled, err := Browser("open", raw); !handled || err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal(handled, err)
		}
	}
	if handled, err := Bundle("Example.app", nil); handled || err != nil {
		t.Fatal(handled, err)
	}
}

func TestEditorHandlers(t *testing.T) {
	t.Setenv("ERUN_OPEN_BIN", "override")
	if ok, err := Editor("open", []string{"-a", "Example", "path"}); ok || err != nil {
		t.Fatal(ok, err)
	}
	for _, raw := range []string{"vscode://vscode-remote/ssh-remote+alias/path", "jetbrains-gateway://connect#type=ssh"} {
		if ok, err := IDELink("open", []string{raw}); ok || err != nil {
			t.Fatal(ok, err)
		}
	}

	if ok, err := IDELink("/Applications/IDE", []string{"--flags"}); ok || err != nil {
		t.Fatal(ok, err)
	}
}

func TestRejectInvalidEditorLinks(t *testing.T) {
	for _, raw := range []string{"file:///tmp/test", "vscode://other/#private", "jetbrains-gateway://user@connect#private"} {
		if ok, err := IDELink("open", []string{raw}); !ok || err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal(ok, err)
		}
	}
}
