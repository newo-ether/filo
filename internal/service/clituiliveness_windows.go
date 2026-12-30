//go:build windows

package service

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const cliFiletimeToUnixOffset = 116444736000000000

var (
	cliNTDLL                     = windows.NewLazySystemDLL("ntdll.dll")
	cliUserenv                   = windows.NewLazySystemDLL("userenv.dll")
	cliNtQueryInformationProcess = cliNTDLL.NewProc("NtQueryInformationProcess")
	cliGetUserProfileDirectory   = cliUserenv.NewProc("GetUserProfileDirectoryW")
)

const (
	cliProcessBasicInformation    uintptr = 0
	cliPebProcessParametersOffset uintptr = 0x20
	cliPebCommandLineOffset       uintptr = 0x70
	cliPebCurrentDirectoryOffset  uintptr = 0x38
)

// cliBasicInformation mirrors PROCESS_BASIC_INFORMATION; only the PEB base
// address is consumed. The 48-byte layout is required: the kernel rejects a
// differently sized buffer.
type cliBasicInformation struct {
	exitStatus                 int32
	_                          int32
	pebBaseAddress             uintptr
	affinityMask               uintptr
	basePriority               int32
	_                          int32
	uniqueProcessId            uintptr
	inheritedFromUniqueProcess uintptr
}

// cliTUIPathExclusions removes infrastructure codex images that are never a
// user terminal: the app-server daemon, the Desktop bundle, the Filo desktop
// runtime and the codex wrapper itself.
var cliTUIPathExclusions = []string{`\app-server-daemon\`, `\desktop-runtime\`,
	`\windowsapps\`, `\.local\bin\`}

// enumerateCLITUIProcesses lists the interactive codex terminals this user
// can inspect: codex.exe images outside the infrastructure paths whose
// command line opens an interactive session. Elevated children belong to a
// higher integrity level and are invisible here; the wrapper records them.
func enumerateCLITUIProcesses() []cliTUIProcess {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil
	}
	sid := user.User.Sid.String()
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	processes := []cliTUIProcess{}
	if err := windows.Process32First(snapshot, &entry); err != nil {
		return nil
	}
	for {
		if strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), "codex.exe") && entry.ProcessID > 4 {
			if process, ok := cliInspectTUIProcess(entry.ProcessID, sid); ok {
				processes = append(processes, process)
			}
		}
		if err := windows.Process32Next(snapshot, &entry); err != nil {
			break
		}
	}
	return processes
}

func cliTerminalPath(image string) bool {
	lowered := strings.ToLower(image)
	for _, exclusion := range cliTUIPathExclusions {
		if strings.Contains(lowered, exclusion) {
			return false
		}
	}
	return true
}

func cliInspectTUIProcess(pid uint32, sid string) (cliTUIProcess, bool) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_VM_READ|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return cliTUIProcess{}, false
	}
	defer windows.CloseHandle(handle)
	if !processMatches(handle, sid, "codex.exe") {
		return cliTUIProcess{}, false
	}
	commandLine, err := cliProcessCommandLine(handle)
	if err != nil || !cliTUICommandLine(commandLine) {
		return cliTUIProcess{}, false
	}
	cwd, err := cliProcessCurrentDirectory(handle)
	if err != nil {
		return cliTUIProcess{}, false
	}
	stamp := liveProcessBirth(handle)
	if stamp <= cliFiletimeToUnixOffset {
		return cliTUIProcess{}, false
	}
	args := cliCommandLineTokens(commandLine)[1:]
	return cliTUIProcess{PID: int(pid), Created: cliKernelBirth(stamp), Cwd: cliLaunchDirectory(cwd, args), Remote: cliTUIIsRemote(commandLine), ResumeID: cliResumeID(args)}, true
}

// cliTUIProfileLocalAppData resolves the current token user's LocalAppData
// through the profile API, independent of process environment variables: a
// service-style helper can start without LOCALAPPDATA set.
func cliTUIProfileLocalAppData() (string, error) {
	if err := cliGetUserProfileDirectory.Find(); err != nil {
		return "", err
	}
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &token); err != nil {
		return "", err
	}
	defer token.Close()
	buffer := make([]uint16, 1024)
	size := uint32(len(buffer))
	success, _, _ := cliGetUserProfileDirectory.Call(uintptr(token), uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&size)))
	if success == 0 {
		return "", errCLITUIProfile
	}
	profile := syscall.UTF16ToString(buffer)
	if profile == "" {
		return "", errCLITUIProfile
	}
	return filepath.Join(profile, "AppData", "Local"), nil
}

func cliReadProcessMemory(handle windows.Handle, address uintptr, size int) ([]byte, error) {
	buffer := make([]byte, size)
	var read uintptr
	err := windows.ReadProcessMemory(handle, address, &buffer[0], uintptr(size), &read)
	if err != nil {
		return nil, err
	}
	if read != uintptr(size) {
		return nil, errProcessMemoryShort
	}
	return buffer, nil
}

func cliProcessProcessParameters(handle windows.Handle) (uintptr, error) {
	var basic cliBasicInformation
	var returned uint32
	status, _, _ := cliNtQueryInformationProcess.Call(uintptr(handle), cliProcessBasicInformation,
		uintptr(unsafe.Pointer(&basic)), uintptr(unsafe.Sizeof(basic)), uintptr(unsafe.Pointer(&returned)))
	if status != 0 || basic.pebBaseAddress == 0 {
		return 0, errProcessMemoryShort
	}
	pointer, err := cliReadProcessMemory(handle, basic.pebBaseAddress+cliPebProcessParametersOffset, 8)
	if err != nil {
		return 0, err
	}
	return cliReadUint64(pointer), nil
}

func cliProcessCommandLine(handle windows.Handle) (string, error) {
	parameters, err := cliProcessProcessParameters(handle)
	if err != nil {
		return "", err
	}
	return cliReadUnicodeString(handle, parameters+cliPebCommandLineOffset)
}

func cliProcessCurrentDirectory(handle windows.Handle) (string, error) {
	parameters, err := cliProcessProcessParameters(handle)
	if err != nil {
		return "", err
	}
	return cliReadUnicodeString(handle, parameters+cliPebCurrentDirectoryOffset)
}

func cliReadUnicodeString(handle windows.Handle, address uintptr) (string, error) {
	if address == 0 {
		return "", errProcessMemoryShort
	}
	head, err := cliReadProcessMemory(handle, address, 16)
	if err != nil {
		return "", err
	}
	length := uint16(head[0]) | uint16(head[1])<<8
	buffer := cliReadUint64(head[8:16])
	if length == 0 || buffer == 0 {
		return "", nil
	}
	if int(length) > 1<<20 {
		return "", errProcessMemoryShort
	}
	body, err := cliReadProcessMemory(handle, buffer, int(length))
	if err != nil {
		return "", err
	}
	wide := make([]uint16, length/2)
	for index := range wide {
		wide[index] = uint16(body[index*2]) | uint16(body[index*2+1])<<8
	}
	return syscall.UTF16ToString(wide), nil
}

func cliReadUint64(bytes []byte) uintptr {
	var value uint64
	for index := 7; index >= 0; index-- {
		value = value<<8 | uint64(bytes[index])
	}
	return uintptr(value)
}

// The wrapper can read the child's exact kernel time before relinquishing
// its handle. Keep the old timestamp format for older desktop workers.
func cliRecordedStart(pid int, fallback string) string {
	if stamp := processBirth(uint32(pid)); stamp != 0 {
		return cliKernelBirth(stamp).Format(time.RFC3339Nano)
	}
	return fallback
}

func cliKernelBirth(stamp uint64) time.Time {
	return time.Unix(0, (int64(stamp)-cliFiletimeToUnixOffset)*100).UTC()
}

// A heartbeat cannot establish ownership of a process the worker cannot
// inspect. Use the gateway's proof for any inaccessible login session.
func verifiedTUIRecords(ctx context.Context, records []cliTUIProcess) []cliTUIProcess {
	if len(records) == 0 || ctx.Err() != nil {
		return nil
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil
	}
	sid := user.User.Sid.String()
	proofs := sync.OnceValue(func() map[uint32]uint64 { return terminalProofs(ctx, codexCLISource) })
	return verifiedWindowsLaunches(ctx, records, func(pid uint32) uint64 {
		return ownedTerminalBirth(pid, sid, "codex.exe")
	}, proofs)
}

func verifiedWindowsLaunches(ctx context.Context, records []cliTUIProcess, birth func(uint32) uint64, proofs func() map[uint32]uint64) []cliTUIProcess {
	valid := records[:0]
	for _, record := range records {
		if ctx.Err() != nil {
			return nil
		}
		if record.PID <= 4 || uint64(record.PID) > 0xffffffff {
			continue
		}
		stamp := birth(uint32(record.PID))
		if stamp == 0 {
			if !record.Remote || !terminalRecordMatches(record, proofs()) {
				continue
			}
		} else if stamp <= cliFiletimeToUnixOffset || !record.Created.Equal(cliKernelBirth(stamp)) {
			continue
		}
		valid = append(valid, record)
	}
	return valid
}

func terminalRecordMatches(record cliTUIProcess, proofs map[uint32]uint64) bool {
	stamp := proofs[uint32(record.PID)]
	return record.Remote && stamp > cliFiletimeToUnixOffset && record.Created.Equal(cliKernelBirth(stamp))
}

// Pre-filter dead children. A denied lookup is deferred to verifiedTUIRecords.
func cliTUIRecordChildAlive(pid int) bool {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err == nil {
		_ = windows.CloseHandle(handle)
		return true
	}
	return cliAccessDenied(err)
}

// cliAccessDenied reports one Win32 access denial. The Win32 code is
// ERROR_ACCESS_DENIED, not the POSIX EACCES constant Go maps it from on other
// platforms, so the comparison must name the Win32 error.
func cliAccessDenied(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && errno == windows.ERROR_ACCESS_DENIED
}
