package service

import (
	"net"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Listing PIDs does not require the ordinary desktop to open an administrative
// SSH process. This filter only bounds stale records, it grants no authority.
func terminalProcessIDs() (map[uint32]bool, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snapshot)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	result := map[uint32]bool{}
	for err = windows.Process32First(snapshot, &e); err == nil; err = windows.Process32Next(snapshot, &e) {
		if strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), "opencode.exe") {
			result[e.ProcessID] = true
		}
	}
	if err != windows.ERROR_NO_MORE_FILES {
		return nil, err
	}
	return result, nil
}

func systemTerminalGateway() bool {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && u.User.Sid.IsWellKnown(windows.WinLocalSystemSid)
}

func terminalOwner(pid uint32, sid string, elevated bool) (uint64, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(h)
	var token windows.Token
	if windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token) != nil {
		return 0, false
	}
	defer token.Close()
	owner, err := token.GetTokenUser()
	if err != nil || owner.User.Sid.String() != sid {
		return 0, false
	}
	var flag, size uint32
	if windows.GetTokenInformation(token, windows.TokenElevation, (*byte)(unsafe.Pointer(&flag)), 4, &size) != nil || size != 4 || (flag != 0) != elevated {
		return 0, false
	}
	if !elevated {
		return 0, true
	}
	if !processImageMatches(h, "opencode.exe") {
		return 0, false
	}
	birth := liveProcessBirth(h)
	return birth, birth != 0
}

func normalTerminalProcess(pid uint32) bool {
	me, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false
	}
	_, ok := terminalOwner(pid, me.User.Sid.String(), false)
	return ok
}

func elevatedTerminalBirth(pid uint32, sid string) (uint64, bool) {
	return terminalOwner(pid, sid, true)
}

func (p *elevatedTerminalPeer) accept(conn net.Conn) bool {
	pipe, ok := conn.(interface{ Fd() uintptr })
	var peer uint32
	return ok && windows.GetNamedPipeServerProcessId(windows.Handle(pipe.Fd()), &peer) == nil &&
		p.matches(peer, elevatedTerminalBirth)
}
