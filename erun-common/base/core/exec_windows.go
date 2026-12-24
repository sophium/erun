//go:build windows

package core

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

// createNoWindow is Win32 CREATE_NO_WINDOW; without it a console child of the
// windowsgui desktop flashes a new console window.
const createNoWindow = 0x08000000

// HideConsoleWindow suppresses that window; inherited stdio handles still work.
func HideConsoleWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= createNoWindow
}

// TerminateProcessTree includes descendants holding pipes and working directories.
func TerminateProcessTree(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		_ = TerminateWindowsTree(cmd.Process.Pid, 0)
	}
}

// TerminateWindowsTree takes a process snapshot and terminates descendants
// before their parents. A nonzero root handle remains owned by the caller.
func TerminateWindowsTree(pid int, root syscall.Handle) error {
	if pid <= 0 || int(uint32(pid)) != pid || pid == os.Getpid() {
		return fmt.Errorf("invalid process tree root %d", pid)
	}
	snapshot, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(snapshot)
	children := map[uint32][]uint32{}
	var entry syscall.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = syscall.Process32First(snapshot, &entry); err == nil; err = syscall.Process32Next(snapshot, &entry) {
		children[entry.ParentProcessID] = append(children[entry.ParentProcessID], entry.ProcessID)
	}
	if !errors.Is(err, syscall.ERROR_NO_MORE_FILES) {
		return err
	}
	var stop func(uint32, syscall.Handle, int64) error
	stop = func(id uint32, h syscall.Handle, parentStart int64) error {
		if id == 0 || id == uint32(os.Getpid()) {
			return fmt.Errorf("refusing to terminate process %d", id)
		}
		if h == 0 {
			const queryLimitedInformation = 0x1000
			handle, e := syscall.OpenProcess(syscall.PROCESS_TERMINATE|queryLimitedInformation, false, id)
			if errors.Is(e, syscall.Errno(87)) {
				return nil
			} // ERROR_INVALID_PARAMETER for an exited PID
			if e != nil {
				return e
			}
			defer syscall.CloseHandle(handle)
			h = handle
		}
		var start, exit, kernel, user syscall.Filetime
		if e := syscall.GetProcessTimes(h, &start, &exit, &kernel, &user); e != nil {
			return e
		}
		// A child older than its apparent parent belongs to a previous PID owner.
		if start.Nanoseconds() < parentStart || exit.HighDateTime != 0 || exit.LowDateTime != 0 {
			return nil
		}
		descendants := children[id]
		delete(children, id)
		var result error
		for _, child := range descendants {
			result = errors.Join(result, stop(child, 0, start.Nanoseconds()))
		}
		return errors.Join(result, syscall.TerminateProcess(h, 1))
	}
	return stop(uint32(pid), root, 0)
}
