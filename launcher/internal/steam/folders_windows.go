package steam

import (
	"path/filepath"
	"syscall"
	"unsafe"
)

func steamFolders() []string {
	var out []string
	for _, k := range []struct {
		root      syscall.Handle
		key, name string
	}{
		{syscall.HKEY_CURRENT_USER, `Software\Valve\Steam`, "SteamPath"},
		{syscall.HKEY_LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Valve\Steam`, "InstallPath"},
	} {
		if p := registryText(k.root, k.key, k.name); p != "" {
			out = append(out, filepath.Clean(p)) // also turns Steam's forward slashes round
		}
	}
	return append(out, `C:\Program Files (x86)\Steam`)
}

func registryText(root syscall.Handle, key, name string) string {
	k, err := syscall.UTF16PtrFromString(key)
	if err != nil {
		return ""
	}
	n, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return ""
	}
	var h syscall.Handle
	if syscall.RegOpenKeyEx(root, k, 0, syscall.KEY_READ, &h) != nil {
		return ""
	}
	defer syscall.RegCloseKey(h)
	var kind uint32
	buf := make([]uint16, 1024)
	size := uint32(len(buf) * 2)
	if syscall.RegQueryValueEx(h, n, nil, &kind, (*byte)(unsafe.Pointer(&buf[0])), &size) != nil || kind != syscall.REG_SZ {
		return ""
	}
	return syscall.UTF16ToString(buf[:size/2])
}
