package core

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func LocalTCPListenerPID(port int) int {
	sockets := map[string]bool{}
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		data, err := os.ReadFile(table)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 10 || fields[3] != "0A" {
				continue
			}
			_, hexPort, _ := strings.Cut(fields[1], ":")
			if p, err := strconv.ParseUint(hexPort, 16, 16); err == nil && int(p) == port {
				sockets["socket:["+fields[9]+"]"] = true
			}
		}
	}
	if len(sockets) == 0 {
		return 0
	}
	return procDescriptorOwner(func(fd string) bool { target, err := os.Readlink(fd); return err == nil && sockets[target] })
}

func FileHeldByProcess(path string) bool {
	want, err := os.Stat(path)
	if err != nil {
		return false
	}
	return procDescriptorOwner(func(fd string) bool { info, err := os.Stat(fd); return err == nil && os.SameFile(want, info) }) > 0
}

func procDescriptorOwner(matches func(string) bool) int {
	processes, _ := os.ReadDir("/proc")
	for _, entry := range processes {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		dir := filepath.Join("/proc", entry.Name(), "fd")
		fds, _ := os.ReadDir(dir)
		for _, fd := range fds {
			if matches(filepath.Join(dir, fd.Name())) {
				return pid
			}
		}
	}
	return 0
}
