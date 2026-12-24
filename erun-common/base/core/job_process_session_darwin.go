//go:build darwin

package core

import (
	"bufio"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// platformSessionProcesses takes pids and states from sysctl and sessions from
// getsid(2): Darwin's `ps -o sess` prints 0 for every process, and Darwin's
// getsid works across sessions.
func platformSessionProcesses() ([]SessionProcess, bool) {
	rows, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, false
	}
	procs := make([]SessionProcess, 0, len(rows))
	for _, r := range rows {
		procs = append(procs, SessionProcess{Pid: int(r.Proc.P_pid), Parent: int(r.Eproc.Ppid), group: int(r.Eproc.Pgid), Zombie: r.Proc.P_stat == 5})
	}
	for index, proc := range procs {
		sid, err := syscall.Getsid(proc.Pid)
		if err != nil {
			// Exited between reads; the settle loop's next pass sees it gone.
			continue
		}
		procs[index].session = sid
	}
	return procs, true
}

// parsePSProcessTable reads pid, ppid, pgid and stat; sessions are filled in by
// the caller. Unparseable rows are dropped.
func parsePSProcessTable(out []byte) []SessionProcess {
	var procs []SessionProcess
	scanner := bufio.NewScanner(strings.NewReader(string(out)))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 4 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		parent, err := strconv.Atoi(fields[1])
		if err != nil {
			continue
		}
		group, err := strconv.Atoi(fields[2])
		if err != nil {
			continue
		}
		procs = append(procs, SessionProcess{Pid: pid, Parent: parent, group: group, Zombie: psStatIsZombie(fields[3])})
	}
	return procs
}

func PlatformProcessZombie(pid int) (bool, bool) {
	if pid <= 0 {
		return false, false
	}
	r, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || r == nil || int(r.Proc.P_pid) != pid {
		return false, false
	}
	return r.Proc.P_stat == 5, true
}
