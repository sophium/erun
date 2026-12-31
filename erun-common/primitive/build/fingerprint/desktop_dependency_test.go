package fingerprint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDesktopSourceEditKeepsDependencyLayers(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(erunRepoRoot(t), "erun-devops/linux/erun-ui/Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	before, _, ok := strings.Cut(string(data), "COPY erun-kit /")
	if !ok || strings.Contains(before, "COPY erun-common /") || strings.Contains(before, "COPY erun-ui /") {
		t.Fatal("expected source copies after dependency installation")
	}
	for _, input := range []string{"package.json yarn.lock", "erun-console/package.json", "erun-kit/package.json", "erun-ui/frontend/package.json", "erun-ui/playwright/package.json", "erun-ui/playwright/yarn.lock"} {
		if !strings.Contains(before, input) {
			t.Errorf("missing dependency input %s", input)
		}
	}
	if strings.Count(before, "yarn install --frozen-lockfile") != 2 || !strings.Contains(before, "yarn playwright install chromium") {
		t.Error("desktop source edits invalidate dependency or browser installation")
	}
}
