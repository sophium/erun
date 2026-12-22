package hostopen

import (
	"fmt"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func File(executable string, args []string) (bool, error) {
	if executable != "explorer" || !(len(args) == 1 || len(args) == 2 && args[0] == "/select,") {
		return false, nil
	}
	path, err := filepath.Abs(args[len(args)-1])
	if err != nil {
		return true, err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return true, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// S_FALSE means the thread already has a compatible apartment and
	// still requires a matching CoUninitialize.
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != syscall.Errno(1) {
		return false, nil
	}
	defer windows.CoUninitialize()
	if len(args) == 1 {
		return true, windows.ShellExecute(0, nil, name, nil, nil, windows.SW_SHOWNORMAL)
	}
	shell := windows.NewLazySystemDLL("shell32.dll")
	create := shell.NewProc("ILCreateFromPathW")
	free := shell.NewProc("ILFree")
	selectItem := shell.NewProc("SHOpenFolderAndSelectItems")
	if create.Find() != nil || free.Find() != nil || selectItem.Find() != nil {
		return false, nil
	}
	pidl, _, _ := create.Call(uintptr(unsafe.Pointer(name)))
	if pidl == 0 {
		return true, fmt.Errorf("cannot locate shell item %q", path)
	}
	defer free.Call(pidl)
	// With zero children, an absolute item ID selects that item in its parent.
	hr, _, _ := selectItem.Call(pidl, 0, 0, 0)
	if int32(hr) < 0 {
		return true, fmt.Errorf("select %q: HRESULT %#x", path, uint32(hr))
	}
	return true, nil
}

func browser(raw string) (bool, error) {
	value, err := windows.UTF16PtrFromString(raw)
	if err != nil {
		return true, err
	}
	return true, windows.ShellExecute(0, nil, value, nil, nil, windows.SW_SHOWNORMAL)
}
