//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

var (
	advapi32                = syscall.NewLazyDLL("advapi32.dll")
	wrapperKernel32         = syscall.NewLazyDLL("kernel32.dll")
	procGetCurrentProcess   = wrapperKernel32.NewProc("GetCurrentProcess")
	procOpenProcessToken    = advapi32.NewProc("OpenProcessToken")
	procGetTokenInformation = advapi32.NewProc("GetTokenInformation")
)

const (
	wrapperTokenQuery        = 0x0008
	wrapperTokenElevation    = 20
	wrapperTokenElevationMax = 4
)

// currentElevated reports whether this process runs with an elevated token.
// Any failure reads as "not elevated", which only ever causes a passthrough.
func currentElevated() (bool, error) {
	var process syscall.Handle
	r, _, _ := procGetCurrentProcess.Call()
	process = syscall.Handle(r)
	var token syscall.Handle
	ok, _, err := procOpenProcessToken.Call(uintptr(process), uintptr(wrapperTokenQuery), uintptr(unsafe.Pointer(&token)))
	if ok == 0 {
		return false, err
	}
	defer syscall.CloseHandle(token)
	var value int32
	var returned uint32
	ok, _, err = procGetTokenInformation.Call(uintptr(token), uintptr(wrapperTokenElevation),
		uintptr(unsafe.Pointer(&value)), uintptr(wrapperTokenElevationMax), uintptr(unsafe.Pointer(&returned)))
	if ok == 0 {
		return false, err
	}
	return value != 0, nil
}
