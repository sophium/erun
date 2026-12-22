// Package hostopen uses native desktop handlers. A false handled result
// leaves the existing platform opener in charge of unsupported requests.
package hostopen

import (
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"

	"github.com/sophium/erun/erun-common/base/core"
)

func Browser(executable, raw string) (bool, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return true, fmt.Errorf("invalid sign-in URL")
	}
	if core.HasBinaryOverride(executable) {
		return false, nil
	}
	return browser(raw)
}

func Bundle(path string, args []string) (bool, error) {
	if runtime.GOOS != "darwin" || filepath.Ext(path) != ".app" || core.HasBinaryOverride("open") {
		return false, nil
	}
	return launchBundle(path, args)
}
