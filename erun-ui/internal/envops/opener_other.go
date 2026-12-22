//go:build !darwin || !cgo

package envops

func nativeHostOpen(string, []string) (bool, error) { return false, nil }
