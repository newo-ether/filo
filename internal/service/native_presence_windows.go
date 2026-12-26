package service

import (
	"golang.org/x/sys/windows"
	"os"
	"unsafe"
)

// The native presence file survives process exit. Query the open file's
// owners without acquiring the application's lock or changing a byte.
func holdsPresence(path string, pid uint32) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	const fileProcessIdsUsingFileInformation = 47
	var status windows.IO_STATUS_BLOCK
	var data struct {
		Count uint32
		IDs   [64]uintptr
	}
	err = windows.NtQueryInformationFile(windows.Handle(f.Fd()), &status, (*byte)(unsafe.Pointer(&data)), uint32(unsafe.Sizeof(data)), fileProcessIdsUsingFileInformation)
	if err != nil || data.Count > uint32(len(data.IDs)) {
		return false
	}
	for _, id := range data.IDs[:data.Count] {
		if id == uintptr(pid) {
			return true
		}
	}
	return false
}
