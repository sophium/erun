package jetbrainsconfig

import (
	"net/url"
	"strings"
)

func GatewayProjectURI(recent RecentProject, token func() string) (string, bool) {
	if strings.TrimSpace(recent.ConfigID) == "" ||
		strings.TrimSpace(recent.ProjectPath) == "" ||
		strings.TrimSpace(recent.LatestUsedIDE.PathToIDE) == "" ||
		strings.TrimSpace(recent.LatestUsedIDE.BuildNumber) == "" {
		return "", false
	}
	productCode := strings.TrimSpace(recent.LatestUsedIDE.ProductCode)
	if productCode == "" {
		productCode = strings.TrimSpace(recent.ProductCode)
	}
	if productCode == "" {
		productCode = "IU"
	}
	values := url.Values{}
	values.Set("type", "ssh")
	values.Set("ssh", recent.ConfigID)
	values.Set("projectPath", recent.ProjectPath)
	values.Set("deploy", "false")
	values.Set("idePath", recent.LatestUsedIDE.PathToIDE)
	values.Set("buildNumber", recent.LatestUsedIDE.BuildNumber)
	values.Set("productCode", productCode)
	values.Set("runFromIdeToken", token())
	return "jetbrains-gateway://connect#" + values.Encode(), true
}
