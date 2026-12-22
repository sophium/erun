//go:build !darwin || !cgo

package hostopen

func launchBundle(string, []string) (bool, error) { return false, nil }
