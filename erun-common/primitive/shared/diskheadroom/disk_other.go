//go:build !darwin && !linux

package diskheadroom

import (
	"errors"
	"time"
)

func nativeDiskAvailable() bool          { return false }
func nativeDevice(string) (string, bool) { return "", false }
func nativeDiskMeasurement(string, time.Duration) (DiskHeadroomMeasurement, error) {
	return DiskHeadroomMeasurement{}, errors.New("native filesystem measurement unavailable")
}
