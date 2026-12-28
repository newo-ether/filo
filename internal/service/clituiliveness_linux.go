package service

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/newo-ether/filo/internal/localuser"
	"golang.org/x/sys/unix"
)

func cliTUIRecordChildAlive(pid int) bool        { return pid > 0 && localuser.Running(uint32(pid)) }
func cliTUIProfileLocalAppData() (string, error) { return localuser.Data(), nil }

func cliWriterOwners(ctx context.Context) map[uint32]uint64 {
	if ctx.Err() != nil {
		return nil
	}
	owners := map[uint32]uint64{}
	for _, t := range enumerateCLITUIProcesses() {
		if t.Created.UnixNano() > 0 {
			owners[uint32(t.PID)] = uint64(t.Created.UnixNano())
		}
	}
	return owners
}

func enumerateCLITUIProcesses() []cliTUIProcess {
	var entries []cliTUIProcess
	localuser.Visit("codex", func(pid uint32, image string) bool {
		if strings.Contains(image, "/app-server-daemon/") || strings.Contains(image, "/desktop-runtime/") {
			return false
		}
		proc := localuser.Proc(pid)
		terminal, err := os.Readlink(filepath.Join(proc, "fd", "0"))
		if err != nil || !(strings.HasPrefix(terminal, "/dev/pts/") || strings.HasPrefix(terminal, "/dev/tty")) {
			return false
		}
		argv := localuser.Args(pid)
		if len(argv) == 0 {
			return false
		}
		cwd, err := os.Readlink(filepath.Join(proc, "cwd"))
		if err != nil || !filepath.IsAbs(cwd) {
			return false
		}
		if !InteractiveCodexArgs(argv[1:]) {
			return false
		}
		for _, a := range argv[1:] {
			if a == "--remote" || strings.HasPrefix(a, "--remote=") {
				return false
			}
		}
		cwd = cliLaunchDirectory(cwd, argv[1:])
		started, ok := linuxProcessStart(proc)
		if !ok || localuser.Image(pid) != image {
			return false
		}
		entries = append(entries, cliTUIProcess{PID: int(pid), Cwd: cwd, Created: started, ResumeID: cliResumeID(argv[1:])})
		return false
	})
	return entries
}

// Use one boot epoch for all probes. Recomputing it as Now minus the
// kernel's whole-second uptime changes a live process's identity on each
// poll, so a terminal admitted by List would disappear before Read.
var linuxBootEpoch = sync.OnceValue(func() time.Time {
	if raw, err := os.ReadFile("/proc/stat"); err == nil {
		for line := range strings.SplitSeq(string(raw), "\n") {
			if n, ok := strings.CutPrefix(line, "btime "); ok {
				if secs, e := strconv.ParseInt(strings.TrimSpace(n), 10, 64); e == nil && secs > 0 {
					return time.Unix(secs, 0)
				}
			}
		}
	}
	var sys unix.Sysinfo_t
	if unix.Sysinfo(&sys) != nil {
		return time.Time{}
	}
	return time.Unix(time.Now().Unix()-int64(sys.Uptime), 0)
})

func linuxProcessStart(proc string) (time.Time, bool) {
	raw, err := os.ReadFile(filepath.Join(proc, "stat"))
	if err != nil {
		return time.Time{}, false
	}
	last := strings.LastIndex(string(raw), ") ")
	if last < 0 {
		return time.Time{}, false
	}
	fields := strings.Fields(string(raw[last+2:]))
	if len(fields) < 20 {
		return time.Time{}, false
	}
	// Field 22 is in USER_HZ ticks since boot (100 on Linux amd64/arm64).
	ticks, err := strconv.ParseInt(fields[19], 10, 64)
	boot := linuxBootEpoch()
	if err != nil || ticks < 0 || boot.IsZero() {
		return time.Time{}, false
	}
	return boot.Add(time.Duration(ticks) * (time.Second / 100)), true
}
