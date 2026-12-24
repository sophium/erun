//go:build (!darwin || !cgo) && !windows && !linux

package hostopen

func File(string, []string) (bool, error) { return false, nil }

func browser(string) (bool, error) { return false, nil }
