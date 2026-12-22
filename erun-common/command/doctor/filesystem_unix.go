//go:build darwin || linux

package doctor

import (
	"fmt"
	"syscall"
)

// These two doctor readings are for display only. Preserve the distinction
// between space available to the caller and free blocks reserved for root.
func doctorFilesystemUsage(flag, path string) ([]byte, bool, error) {
	if flag != "-i" && flag != "-h" {
		return nil, false, nil
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(path, &fs); err != nil {
		return nil, true, err
	}
	total, free, available := uint64(fs.Files), uint64(fs.Ffree), uint64(fs.Ffree)
	unit := "inodes"
	if flag == "-h" {
		block := uint64(fs.Bsize)
		total, free, available = uint64(fs.Blocks)*block, uint64(fs.Bfree)*block, uint64(fs.Bavail)*block
		unit = "GiB"
	}
	used := total - min(total, free)
	pct := float64(used) * 100 / float64(max(1, used+available))
	format := func(v uint64) string {
		if flag == "-h" {
			return fmt.Sprintf("%.2f", float64(v)/(1<<30))
		}
		return fmt.Sprint(v)
	}
	return []byte(fmt.Sprintf("Path\tTotal (%s)\tUsed\tAvailable\tUse%%\n%s\t%s\t%s\t%s\t%.0f%%\n", unit, path, format(total), format(used), format(available), pct)), true, nil
}
