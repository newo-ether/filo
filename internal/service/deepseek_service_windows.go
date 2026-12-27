package service

import (
	"net"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// The pipe must belong to the Node child of the running dsh service. A user
// Electron process, another node.exe and a stale PID are not valid owners.
func isHarnessServicePipe(conn net.Conn, pid uint32) bool {
	pipe, ok := conn.(interface{ Fd() uintptr })
	if !ok || pid == 0 {
		return false
	}
	var peer uint32
	if windows.GetNamedPipeServerProcessId(windows.Handle(pipe.Fd()), &peer) != nil || peer != pid {
		return false
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || !user.User.Sid.IsWellKnown(windows.WinLocalSystemSid) || !ownedProcess(peer, "node.exe") {
		return false
	}
	node, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION, false, peer)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(node)
	var info windows.PROCESS_BASIC_INFORMATION
	if windows.NtQueryInformationProcess(node, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil) != nil {
		return false
	}
	manager, err := mgr.Connect()
	if err != nil {
		return false
	}
	defer manager.Disconnect()
	service, err := manager.OpenService("dsh")
	if err != nil {
		return false
	}
	defer service.Close()
	status, err := service.Query()
	return err == nil && status.State == svc.Running && status.ProcessId != 0 && uintptr(status.ProcessId) == info.InheritedFromUniqueProcessId && ownedProcess(status.ProcessId, "nssm.exe")
}
