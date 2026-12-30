package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The windows of Windows Explorer to choose a folder or a file (IFileOpenDialog). It is a COM object: a pointer to a table of functions, called by
// their position in it. The positions and numbers are from shobjidl_core.h.

var (
	user32                    = windows.NewLazySystemDLL("user32.dll")
	ole32                     = windows.NewLazySystemDLL("ole32.dll")
	shell32                   = windows.NewLazySystemDLL("shell32.dll")
	coCreateInstance          = ole32.NewProc("CoCreateInstance")
	createItemFromParsingName = shell32.NewProc("SHCreateItemFromParsingName")
	createWindowEx            = user32.NewProc("CreateWindowExW")
	destroyWindow             = user32.NewProc("DestroyWindow")
	setForegroundWindow       = user32.NewProc("SetForegroundWindow")
	setProcessDpiAwarenessCtx = user32.NewProc("SetProcessDpiAwarenessContext")
	clsidFileOpenDialog, _    = windows.GUIDFromString("{DC1C5A9C-E88A-4DDE-A5A1-60F82A20AEF7}")
	iidFileOpenDialog, _      = windows.GUIDFromString("{D57C7288-D4AD-4768-BE02-9D969532D960}")
	iidShellItem, _           = windows.GUIDFromString("{43826D1E-E718-42EE-BC55-A1E261C37BFE}")
	errCancelled              = syscall.Errno(0x800704C7)
	perMonitorV2              = ^uintptr(3)
)

type comObject struct{ table *[32]uintptr }

// Arguments are often addresses of Go variables. The line below makes Go keep those in place until Windows is done.
//
//go:uintptrescapes
func (o *comObject) call(position int, args ...uintptr) error {
	r, _, _ := syscall.SyscallN(o.table[position], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	if int32(r) < 0 {
		return syscall.Errno(uint32(r))
	}
	return nil
}

func (o *comObject) release() { o.call(2) }

var picking sync.Mutex

const pickFolders, onlyRealFiles, keepDirectory, mustExist = 0x20, 0x40, 0x8, 0x1000

func pickFolder(title, start string) (string, error) {
	return pick(title, start, pickFolders|onlyRealFiles, nil)
}

func pickMap(title string) (string, error) {
	return pick(title, "", onlyRealFiles|keepDirectory|mustExist, mapTypes)
}

type fileType struct{ name, pattern *uint16 }

// Not a local variable: Go may move those while Windows has their address.
var mapTypes = []fileType{{windows.StringToUTF16Ptr("Maps (*.bsp, *.bsp.bz2)"), windows.StringToUTF16Ptr("*.bsp;*.bsp.bz2")}}

func pick(title, start string, options uintptr, types []fileType) (string, error) {
	if !picking.TryLock() {
		return "", errors.New("the window is already open")
	}
	defer picking.Unlock()
	runtime.LockOSThread() // windows and COM belong to a thread
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil || err == syscall.Errno(1) { // 1: already done
		defer windows.CoUninitialize()
	}
	if setProcessDpiAwarenessCtx.Find() == nil { // otherwise it is blurry on a scaled screen. Windows 10 and newer
		setProcessDpiAwarenessCtx.Call(perMonitorV2)
	}

	var d *comObject
	const inProcess = 1
	if r, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&clsidFileOpenDialog)), 0, inProcess, uintptr(unsafe.Pointer(&iidFileOpenDialog)), uintptr(unsafe.Pointer(&d))); int32(r) < 0 || d == nil {
		return "", fmt.Errorf("no window: %#x", uint32(r))
	}
	defer d.release()
	const show, setFileTypes, setOptions, setFolder, setTitle, getResult = 3, 4, 9, 12, 17, 20
	if err := d.call(setOptions, options); err != nil {
		return "", err
	}
	if len(types) > 0 {
		if err := d.call(setFileTypes, uintptr(len(types)), uintptr(unsafe.Pointer(&types[0]))); err != nil {
			return "", err
		}
	}
	if t, err := windows.UTF16PtrFromString(title); err == nil {
		d.call(setTitle, uintptr(unsafe.Pointer(t)))
	}
	if _, err := os.Stat(start); start != "" && err == nil {
		var item *comObject
		p, err := windows.UTF16PtrFromString(start)
		if err == nil {
			createItemFromParsingName.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&item)))
		}
		if item != nil {
			d.call(setFolder, uintptr(unsafe.Pointer(item)))
			item.release()
		}
	}

	// An invisible owner that is always on top, because the browser is in front and the app has no window of its own.
	const topmost, toolWindow, popup, visible = 0x8, 0x80, 0x80000000, 0x10000000
	owner, _, _ := createWindowEx.Call(topmost|toolWindow, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("STATIC"))), 0, popup|visible, 200, 200, 0, 0, 0, 0, 0, 0)
	if owner != 0 {
		defer destroyWindow.Call(owner)
		setForegroundWindow.Call(owner)
	}
	if err := d.call(show, owner); err == errCancelled {
		return "", nil
	} else if err != nil {
		return "", err
	}
	var chosen *comObject
	if err := d.call(getResult, uintptr(unsafe.Pointer(&chosen))); err != nil {
		return "", err
	}
	defer chosen.release()
	const getDisplayName, asPath = 5, 0x80058000
	var path *uint16
	if err := chosen.call(getDisplayName, asPath, uintptr(unsafe.Pointer(&path))); err != nil {
		return "", err
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(path))
	return windows.UTF16PtrToString(path), nil
}
