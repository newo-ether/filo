package codexshim

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Desktop can launch the bridge through an Electron utility process. Pin both
// that process and its same-image Desktop parent, never a global process name.
// A separately launched CLI (including one in an integrated terminal) is not
// owned by Desktop. Compare creation times to reject a recycled parent PID.
func watchDesktop() (<-chan struct{}, func()) {
	noop := func() {}
	var handles []windows.Handle
	var image string
	child := windows.CurrentProcess()
	for len(handles) < 8 {
		var info windows.PROCESS_BASIC_INFORMATION
		if windows.NtQueryInformationProcess(child, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil) != nil {
			break
		}
		parent, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(info.InheritedFromUniqueProcessId))
		if err != nil {
			break
		}
		path := desktopParent(child, parent)
		if path == "" || (image != "" && !sameName(image, path)) {
			windows.CloseHandle(parent)
			break
		}
		image = path
		handles = append(handles, parent)
		child = parent
	}
	if len(handles) == 0 {
		return nil, noop
	}
	cancel, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		for _, h := range handles {
			windows.CloseHandle(h)
		}
		return nil, noop
	}
	logDiagnostic("desktopWatch pid=%d owners=%d", os.Getpid(), len(handles))
	done, joined := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(joined)
		i, err := windows.WaitForMultipleObjects(append(handles, cancel), false, windows.INFINITE)
		if err != nil {
			logDiagnostic("desktopWatch failed: %v", err)
		} else if i < uint32(len(handles)) {
			close(done)
		}
	}()
	return done, func() {
		windows.SetEvent(cancel)
		<-joined
		windows.CloseHandle(cancel)
		for _, h := range handles {
			windows.CloseHandle(h)
		}
	}
}

func desktopParent(child, parent windows.Handle) string {
	var before, after, unused windows.Filetime
	if windows.GetProcessTimes(parent, &before, &unused, &unused, &unused) != nil ||
		windows.GetProcessTimes(child, &after, &unused, &unused, &unused) != nil || before.Nanoseconds() > after.Nanoseconds() {
		return ""
	}
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(parent, 0, &buf[0], &n) != nil {
		return ""
	}
	path := windows.UTF16ToString(buf[:n])
	if name := filepath.Base(path); sameName(name, "ChatGPT.exe") ||
		(sameName(name, "Codex.exe") && sameName(filepath.Base(filepath.Dir(path)), "app")) {
		return path
	}
	return ""
}

// PROC_THREAD_ATTRIBUTE_JOB_LIST (WinBase.h). Assign at process creation so
// that even a hard kill between CreateProcess and its return cannot orphan a
// running server. No other process receives the job handle. Tools started by
// Codex automatically leave this job; existing outer jobs still apply.
const procThreadAttributeJobList = 0x0002000d

func startOwned(cmd *exec.Cmd) (*nativeChild, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	if err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	pi, err := launchInJob(cmd, job)
	if err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	windows.CloseHandle(pi.Thread)
	c := &nativeChild{pid: int(pi.ProcessId), done: make(chan struct{})}
	c.kill = func() { _ = windows.TerminateProcess(pi.Process, 1) }
	c.release = func() {
		windows.CloseHandle(job)
		windows.CloseHandle(pi.Process)
	}
	go func() {
		defer close(c.done)
		c.code = 1
		var status uint32
		if _, err := windows.WaitForSingleObject(pi.Process, windows.INFINITE); err == nil &&
			windows.GetExitCodeProcess(pi.Process, &status) == nil && status <= 255 {
			c.code = int(status)
		}
	}()
	return c, nil
}

// Only the three standard streams may cross into the child. In bridge mode
// stdin and stdout map to NUL; Desktop's JSONL pipes stay with the shim.
func launchInJob(cmd *exec.Cmd, job windows.Handle) (windows.ProcessInformation, error) {
	var pi windows.ProcessInformation
	attrs, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		return pi, err
	}
	defer attrs.Delete()
	if err = attrs.Update(procThreadAttributeJobList, unsafe.Pointer(&job), unsafe.Sizeof(job)); err != nil {
		return pi, err
	}
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return pi, err
	}
	defer null.Close()
	var std [3]windows.Handle
	for i, stream := range []any{cmd.Stdin, cmd.Stdout, cmd.Stderr} {
		file, ok := stream.(*os.File)
		if stream == nil || stream == io.Discard {
			file = null
		} else if !ok || file == nil {
			return pi, fmt.Errorf("unsupported native stream %d", i)
		}
		self := windows.CurrentProcess()
		err = windows.DuplicateHandle(self, windows.Handle(file.Fd()), self, &std[i], 0, true, windows.DUPLICATE_SAME_ACCESS)
		runtime.KeepAlive(file)
		if err != nil {
			return pi, err
		}
		defer windows.CloseHandle(std[i])
	}
	if err = attrs.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&std[0]), unsafe.Sizeof(std)); err != nil {
		return pi, err
	}
	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdInput, si.StdOutput, si.StdErr = std[0], std[1], std[2]
	si.ProcThreadAttributeList = attrs.List()
	app, err := windows.UTF16PtrFromString(cmd.Path)
	if err != nil {
		return pi, err
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(cmd.Args))
	if err != nil {
		return pi, err
	}
	env := cmd.Environ()
	sort.SliceStable(env, func(i, j int) bool { return strings.ToUpper(env[i]) < strings.ToUpper(env[j]) })
	var block []uint16
	for _, entry := range env {
		value, err := windows.UTF16FromString(entry)
		if err != nil {
			return pi, err
		}
		block = append(block, value...)
	}
	block = append(block, 0, 0)
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT)
	err = windows.CreateProcess(app, line, nil, nil, true, flags, &block[0], nil, &si.StartupInfo, &pi)
	return pi, err
}
