package service

import (
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The gateway publishes facts, never process handles, user-supplied paths,
// command lines, or a way to invoke a privileged operation.
type terminalProof struct {
	PID     uint32
	Started uint64
	Source  string
}

func processBirth(pid uint32) uint64 {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(h)
	return liveProcessBirth(h)
}

func liveProcessBirth(h windows.Handle) uint64 {
	var started, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &started, &exited, &kernel, &user) != nil {
		return 0
	}
	state, err := windows.WaitForSingleObject(h, 0)
	if err != nil || state != uint32(windows.WAIT_TIMEOUT) {
		return 0
	}
	return uint64(started.HighDateTime)<<32 | uint64(started.LowDateTime)
}

func ownedTerminalBirth(pid uint32, sid, image string) uint64 {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(h)
	if !processMatches(h, sid, image) || image == "codex.exe" && !interactiveTerminalImage(h) {
		return 0
	}
	return liveProcessBirth(h)
}

func processMatches(h windows.Handle, sid, image string) bool {
	var token windows.Token
	if windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token) != nil {
		return false
	}
	defer token.Close()
	owner, err := token.GetTokenUser()
	if err != nil || owner.User.Sid.String() != sid {
		return false
	}
	return processImageMatches(h, image)
}

func processImageMatches(h windows.Handle, image string) bool {
	buf := make([]uint16, 32768)
	length := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &length) != nil {
		return false
	}
	path := windows.UTF16ToString(buf[:length])
	if !strings.EqualFold(filepath.Base(path), image) {
		return false
	}
	return image != "codex.exe" || cliTerminalPath(path)
}

// Ask the kernel for only the command line of the already authenticated
// same-user Codex image. Neither the prompt nor the arguments leave this call.
func interactiveTerminalImage(h windows.Handle) bool {
	const processCommandLineInformation = 60
	b := make([]byte, 65536+unsafe.Sizeof(windows.NTUnicodeString{}))
	var size uint32
	if windows.NtQueryInformationProcess(h, processCommandLineInformation, unsafe.Pointer(&b[0]), uint32(len(b)), &size) != nil || int(size) > len(b) || uintptr(size) < unsafe.Sizeof(windows.NTUnicodeString{}) {
		return false
	}
	line := (*windows.NTUnicodeString)(unsafe.Pointer(&b[0]))
	base := uintptr(unsafe.Pointer(&b[0]))
	offset := uintptr(unsafe.Pointer(line.Buffer)) - base
	if line.Length == 0 || line.Length%2 != 0 || line.Length > line.MaximumLength || offset < unsafe.Sizeof(*line) || offset > uintptr(size) || offset+uintptr(line.MaximumLength) > uintptr(size) {
		return false
	}
	tokens := cliCommandLineTokens(line.String())
	return len(tokens) > 0 && tokens[0] != "" && interactiveTerminalArgs(tokens[1:], true)
}

// A desktop, Windows Terminal, RDP and SSH can all run the same user's
// native CLI with different access tokens. Match the principal and actual
// process image, never the login session, parent shell or privilege level.
func terminalSnapshot(sid string, allowed map[string]string) []terminalProof {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	result := make([]terminalProof, 0)
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		image := strings.ToLower(windows.UTF16ToString(entry.ExeFile[:]))
		source, ok := allowed[image]
		if !ok || entry.ProcessID <= 4 {
			continue
		}
		start := ownedTerminalBirth(entry.ProcessID, sid, image)
		if start == 0 {
			continue
		}
		if len(result) >= terminalProofLimit {
			return nil
		}
		result = append(result, terminalProof{entry.ProcessID, start, source})
	}
	if err != windows.ERROR_NO_MORE_FILES {
		return nil
	}
	return result
}
