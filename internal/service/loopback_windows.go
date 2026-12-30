package service

import (
	"encoding/binary"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"strings"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Verify the connected flow, not just the listening port. A stale service
// record must never send a local API credential to a replacement listener.
func nativeTCPPeer(conn net.Conn, pid uint32, executables ...string) bool {
	return ownedProcess(pid, executables...) && loopbackFlowOwned(conn, pid)
}

func loopbackFlowOwned(conn net.Conn, pid uint32) bool {
	local, ok := conn.LocalAddr().(*net.TCPAddr)
	remote, ok2 := conn.RemoteAddr().(*net.TCPAddr)
	if !ok || !ok2 || !local.IP.Equal(net.IPv4(127, 0, 0, 1)) || !remote.IP.Equal(local.IP) {
		return false
	}
	return tcpFlowOwned(local.Port, remote.Port, pid)
}

func ownedProcess(pid uint32, executables ...string) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
		return false
	}
	match := false
	file := filepath.Base(windows.UTF16ToString(buf[:n]))
	for _, name := range executables {
		if strings.EqualFold(file, name) {
			match = true
			break
		}
	}
	if !match {
		return false
	}
	var token windows.Token
	if windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token) != nil {
		return false
	}
	defer token.Close()
	us, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false
	}
	owner, err := token.GetTokenUser()
	if err != nil || !us.User.Sid.Equals(owner.User.Sid) {
		return false
	}
	return true
}

// A hint avoids repeated full process snapshots during one request. Always
// reopen and check the process and its user before accepting it.
var desktopProcessHint atomic.Uint32

// Service records survive the GUI. Only the selected user's open Desktop
// may expose the Desktop scope, even when a TUI uses the same service.
func nativeAppRunning(name string) bool {
	if pid := desktopProcessHint.Load(); pid != 0 && ownedProcess(pid, name) {
		return true
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), name) && ownedProcess(entry.ProcessID, name) {
			desktopProcessHint.Store(entry.ProcessID)
			return true
		}
	}
	return false
}

var getExtendedTCPTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

func tcpFlowOwned(client, server int, pid uint32) bool {
	return pid > 0 && tcpFlowOwner(client, server) == pid
}

// The incoming connection is the reverse of the outgoing ones used by
// loopbackFlowOwned. Resolve it from the established kernel flow only.
func cliPumpPeer(req *http.Request) int {
	local, ok := req.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	remote, err := netip.ParseAddrPort(req.RemoteAddr)
	if !ok || err != nil || !local.IP.Equal(net.IPv4(127, 0, 0, 1)) || remote.Addr() != netip.AddrFrom4([4]byte{127, 0, 0, 1}) {
		return 0
	}
	return int(tcpFlowOwner(local.Port, int(remote.Port())))
}

func tcpFlowOwner(client, server int) uint32 {
	// MIB_TCPTABLE_OWNER_PID for AF_INET, TCP_TABLE_OWNER_PID_CONNECTIONS.
	const tableClass = 4
	const rowSize = 24
	size := uint32(64 * 1024)
	for attempt := 0; attempt < 4 && size >= 4 && size <= 16<<20; attempt++ {
		data := make([]byte, size)
		status, _, _ := getExtendedTCPTable.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, tableClass, 0)
		if status == uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			continue
		}
		if status != 0 {
			return 0
		}
		rows := int(binary.LittleEndian.Uint32(data))
		if rows < 0 || rows > (len(data)-4)/rowSize {
			return 0
		}
		for i := 0; i < rows; i++ {
			r := data[4+i*rowSize:]
			if binary.LittleEndian.Uint32(r) == 5 &&
				binary.BigEndian.Uint32(r[4:]) == 0x7f000001 && binary.BigEndian.Uint32(r[12:]) == 0x7f000001 &&
				int(binary.BigEndian.Uint16(r[8:])) == server && int(binary.BigEndian.Uint16(r[16:])) == client {
				return binary.LittleEndian.Uint32(r[20:])
			}
		}
		return 0
	}
	return 0
}
