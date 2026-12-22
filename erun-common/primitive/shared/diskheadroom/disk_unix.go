//go:build darwin || linux

package diskheadroom

import (
	"context"
	"strconv"
	"syscall"
	"time"

	"github.com/sophium/erun/erun-common/base/core"
)

func nativeDiskAvailable() bool { return !core.HasBinaryOverride("df") }

// Compare filesystem device IDs directly, including paths containing spaces.
func nativeDevice(path string) (string, bool) {
	var st syscall.Stat_t
	if syscall.Stat(path, &st) != nil {
		return "", false
	}
	return strconv.FormatUint(uint64(st.Dev), 10), true
}

func nativeDiskMeasurement(path string, limit time.Duration) (DiskHeadroomMeasurement, error) {
	type result struct {
		stat syscall.Statfs_t
		err  error
	}
	// Statfs can block on network filesystems. Never block a late result
	// on a caller that has already hit its preflight deadline.
	done := make(chan result, 1)
	go func() {
		var r result
		r.err = syscall.Statfs(path, &r.stat)
		done <- r
	}()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-timer.C:
		return DiskHeadroomMeasurement{}, context.DeadlineExceeded
	case r := <-done:
		if r.err != nil {
			return DiskHeadroomMeasurement{}, r.err
		}
		size := uint64(r.stat.Bsize)
		return DiskHeadroomMeasurement{Free: uint64(r.stat.Bavail) * size, Total: uint64(r.stat.Blocks) * size, Path: path}, nil
	}
}
