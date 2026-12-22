//go:build !darwin || !cgo

package codesign

func nativeSignature(string) (bool, bool) { return false, false }
func nativeUnlock(string) bool            { return false }
