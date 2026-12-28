package service

import (
	"os"
	"slices"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The native presence file survives process exit. Query the open file's
// owners without acquiring the application's lock or changing a byte.
func holdsPresence(path string, pid uint32) bool {
	return presenceProbe(path)(pid)
}

// One kernel query reports every open owner. Share its answer only while
// comparing candidates for this one file in this scan. A later access or
// write must always obtain new evidence.
func presenceProbe(path string) func(uint32) bool {
	pids := presencePIDs(path)
	return func(pid uint32) bool { return pid != 0 && slices.Contains(pids, uintptr(pid)) }
}

func presencePIDs(path string) []uintptr {
	f, err := os.Open(path)
	if err != nil {
		return nil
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
		return nil
	}
	return data.IDs[:data.Count]
}
