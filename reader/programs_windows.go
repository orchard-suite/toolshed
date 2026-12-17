//go:build windows

package reader

import (
	"runtime"
	"syscall"
	"unsafe"
)

const (
	uninstallKey = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`
	packagesKey  = `Software\Classes\Local Settings\Software\Microsoft\Windows\CurrentVersion\AppModel\Repository\Packages`

	errNoMoreItems syscall.Errno = 259
)

// installedPrograms reads Windows' installed programs, machine-wide in
// both registry views and the person's own, and the MSIX packages
// installed for the person.
func installedPrograms() []Program {
	var out []Program
	for _, view := range []uint32{syscall.KEY_WOW64_64KEY, syscall.KEY_WOW64_32KEY} {
		out = append(out, uninstallEntries(syscall.HKEY_LOCAL_MACHINE, view, "installer")...)
	}
	out = append(out, uninstallEntries(syscall.HKEY_CURRENT_USER, 0, "user-installer")...)
	eachSubkey(syscall.HKEY_CURRENT_USER, packagesKey, 0, func(name string, k syscall.Handle) {
		if p, ok := packageProgram(name, stringValue(k, "DisplayName")); ok {
			out = append(out, p)
		}
	})
	return out
}

func uninstallEntries(root syscall.Handle, view uint32, via string) []Program {
	var out []Program
	eachSubkey(root, uninstallKey, view, func(_ string, k syscall.Handle) {
		if name := stringValue(k, "DisplayName"); name != "" {
			out = append(out, Program{Name: name, Version: stringValue(k, "DisplayVersion"), Via: via})
		}
	})
	return out
}

// eachSubkey opens each subkey of root\path for reading and hands it to
// fn with its name. A key that is not there has no subkeys.
func eachSubkey(root syscall.Handle, path string, view uint32, fn func(name string, k syscall.Handle)) {
	var parent syscall.Handle
	if syscall.RegOpenKeyEx(root, syscall.StringToUTF16Ptr(path), 0, syscall.KEY_READ|view, &parent) != nil {
		return
	}
	defer syscall.RegCloseKey(parent)
	// Windows enumerates a key's subkeys on one thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	buf := make([]uint16, 512)
	for i := uint32(0); ; i++ {
		n := uint32(len(buf))
		err := syscall.RegEnumKeyEx(parent, i, &buf[0], &n, nil, nil, nil, nil)
		if err == errNoMoreItems {
			return
		}
		if err != nil {
			continue
		}
		name := syscall.UTF16ToString(buf[:n])
		var k syscall.Handle
		if syscall.RegOpenKeyEx(parent, syscall.StringToUTF16Ptr(name), 0, syscall.KEY_READ|view, &k) != nil {
			continue
		}
		fn(name, k)
		syscall.RegCloseKey(k)
	}
}

// stringValue reads a string value, or empty.
func stringValue(k syscall.Handle, name string) string {
	var typ, size uint32
	key := syscall.StringToUTF16Ptr(name)
	if syscall.RegQueryValueEx(k, key, nil, &typ, nil, &size) != nil || size < 2 || (typ != syscall.REG_SZ && typ != syscall.REG_EXPAND_SZ) {
		return ""
	}
	buf := make([]uint16, size/2+1)
	if syscall.RegQueryValueEx(k, key, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &size) != nil {
		return ""
	}
	return syscall.UTF16ToString(buf)
}
