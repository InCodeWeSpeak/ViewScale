package host

import (
	"os/user"
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// HasDesktop is whether the computer has a desktop to share: Windows always
// does.
func HasDesktop() bool { return true }

// S-1-5-18 is the local system account.
func IsSystem() bool {
	current, err := user.Current()
	return err == nil && current.Uid == "S-1-5-18"
}

// RtlGetVersion, which no application manifest shims.
func osVersion() string {
	var info struct {
		size          uint32
		major, minor  uint32
		build         uint32
		platform      uint32
		serviceLength [128]uint16
	}
	info.size = uint32(unsafe.Sizeof(info))
	status, _, _ := syscall.NewLazyDLL("ntdll.dll").NewProc("RtlGetVersion").
		Call(uintptr(unsafe.Pointer(&info)))
	if status != 0 {
		return ""
	}
	// Windows 11 reports itself as 10.0; the build separates them.
	name := strconv.FormatUint(uint64(info.major), 10)
	if info.major == 10 && info.build >= 22000 {
		name = "11"
	}
	return name + " (build " + strconv.FormatUint(uint64(info.build), 10) + ")"
}

// elevated is a full token: an administrator who answered a consent prompt, or
// an account UAC does not filter.
func elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }
