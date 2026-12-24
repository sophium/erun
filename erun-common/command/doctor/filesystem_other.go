//go:build !darwin && !linux

package doctor

func doctorFilesystemUsage(string, string) ([]byte, bool, error) { return nil, false, nil }
