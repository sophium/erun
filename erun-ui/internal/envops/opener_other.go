//go:build (!darwin || !cgo) && !windows && !linux

package envops

func nativeHostOpen(string, []string) (bool, error) { return false, nil }
