//go:build !plugin && windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

func sessionsExecutable() string {
	// Electron Builder records the current-user installation location under its app GUID.
	if key, err := registry.OpenKey(registry.CURRENT_USER, `Software\8d3e49a2-7430-55a1-83de-d43ed59c091d`, registry.QUERY_VALUE); err == nil {
		root, _, readErr := key.GetStringValue("InstallLocation")
		key.Close()
		if readErr == nil && filepath.IsAbs(root) {
			exe := filepath.Join(root, "Harness Sessions.exe")
			if info, err := os.Stat(exe); err == nil && info.Mode().IsRegular() && supportsSessionLaunch(exe) {
				return exe
			}
		}
	}
	root := os.Getenv("LOCALAPPDATA")
	if root == "" {
		return ""
	}
	exe := filepath.Join(root, "Programs", "harness-sessions", "Harness Sessions.exe")
	if info, err := os.Stat(exe); err == nil && info.Mode().IsRegular() && supportsSessionLaunch(exe) {
		return exe
	}
	return ""
}

// The launch argument was introduced in Harness Sessions 1.8.4.
func supportsSessionLaunch(exe string) bool {
	file, err := syscall.UTF16PtrFromString(exe)
	if err != nil {
		return false
	}
	version := syscall.NewLazyDLL("version.dll")
	size, _, _ := version.NewProc("GetFileVersionInfoSizeW").Call(uintptr(unsafe.Pointer(file)), 0)
	if size == 0 || size > 16*1024*1024 {
		return false
	}
	data := make([]byte, int(size))
	ok, _, _ := version.NewProc("GetFileVersionInfoW").Call(uintptr(unsafe.Pointer(file)), 0, size, uintptr(unsafe.Pointer(&data[0])))
	if ok == 0 {
		return false
	}
	var info unsafe.Pointer
	var length uint32
	root, _ := syscall.UTF16PtrFromString(`\`)
	ok, _, _ = version.NewProc("VerQueryValueW").Call(uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(root)), uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&length)))
	if ok == 0 || length < 16 || info == nil {
		return false
	}
	values := (*[4]uint32)(info)
	if values[0] != 0xfeef04bd {
		return false
	}
	return supportsSessionVersion(values[2], values[3])
}

func supportsSessionVersion(ms, ls uint32) bool {
	major, minor, patch := ms>>16, ms&0xffff, ls>>16
	return major > 1 || major == 1 && (minor > 8 || minor == 8 && patch >= 4)
}

func launchSession(exe, agent, id string) error {
	cmd := exec.Command(exe, "--open-session", agent, id)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
