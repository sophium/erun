//go:build !linux && (!darwin || !cgo)

package core

import (
	"runtime"
	"strconv"
	"strings"
)

func LocalTCPListenerPID(port int) int {
	if runtime.GOOS == "windows" {
		return 0
	}
	out, err := Command("lsof", "-nP", "-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN", "-t").Output()
	fields := strings.Fields(string(out))
	if err != nil || len(fields) == 0 {
		return 0
	}
	pid, _ := strconv.Atoi(fields[0])
	return pid
}
func FileHeldByProcess(path string) bool {
	return runtime.GOOS != "windows" && Command("lsof", "-nP", "-t", "--", path).Run() == nil
}
