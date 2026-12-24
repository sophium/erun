package core

import (
	"strings"
	"testing"
)

func TestCommandPreviewProtectsValuesAndKeepsResourceNames(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		visible string
	}{
		{"kubectl", []string{"delete", "secret", "gateway-credentials", "--token", "privateValue"}, "gateway-credentials"},
		{"erun", []string{"mint-token", "erun-mcp:team/dev", "--password=privateValue"}, "team/dev"},
		{"kubectl", []string{"exec", "deployment/runtime", "--", "/bin/sh", "-lc", "echo privateValue"}, "deployment/runtime"},
		{"curl", []string{"https://user:privateValue@example.com/path?key=privateValue", "-H", "Authorization: Bearer privateValue"}, "example.com"},
	} {
		got := CommandPreview("", tc.name, tc.args)
		if strings.Contains(got, "privateValue") || !strings.Contains(got, tc.visible) {
			t.Errorf("unexpected preview %q", got)
		}
	}
}
