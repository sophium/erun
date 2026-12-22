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
