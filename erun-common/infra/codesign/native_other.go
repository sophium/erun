//go:build !darwin || !cgo

package codesign

import "errors"

func nativeSignature(string) (bool, bool) { return false, false }
func nativeUnlock(string) bool            { return false }

func nativeSign(string, string) error {
	return errors.New("native signing requires the macOS Security framework")
}
