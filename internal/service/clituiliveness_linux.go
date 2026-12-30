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
	for _, t := range linuxTUIProcesses(true) {
		if t.Created.UnixNano() > 0 {
			owners[uint32(t.PID)] = uint64(t.Created.UnixNano())
		}
	}
	return owners
}

func enumerateCLITUIProcesses() []cliTUIProcess {
	return linuxTUIProcesses(false)
}

func linuxTUIProcesses(allowEmbedded bool) []cliTUIProcess {
	var entries []cliTUIProcess
	localuser.Visit("codex", func(pid uint32, image string) bool {
		if p, ok := linuxTUIProcess(pid, image, allowEmbedded); ok {
			entries = append(entries, p)
		}
		return false
	})
	return entries
}

func linuxTUIProcess(pid uint32, image string, allowEmbedded bool) (cliTUIProcess, bool) {
	if strings.Contains(image, "/app-server-daemon/") || strings.Contains(image, "/desktop-runtime/") {
		return cliTUIProcess{}, false
	}
	proc := localuser.Proc(pid)
	started, tty := linuxProcessIdentity(proc)
	if started.IsZero() || tty == 0 {
		return cliTUIProcess{}, false
	}
	fd := filepath.Join(proc, "fd", "0")
	terminal, err := os.Readlink(fd)
	var device unix.Stat_t
	if err != nil || unix.Stat(fd, &device) != nil || !linuxTerminalInput(terminal, tty, device) {
		return cliTUIProcess{}, false
	}
	argv := localuser.Args(pid)
	if len(argv) == 0 {
		return cliTUIProcess{}, false
	}
	cwd, err := os.Readlink(filepath.Join(proc, "cwd"))
	if err != nil || !filepath.IsAbs(cwd) {
		return cliTUIProcess{}, false
	}
	if !interactiveTerminalArgs(argv[1:], allowEmbedded) {
		return cliTUIProcess{}, false
	}
	for _, a := range argv[1:] {
		if a == "--remote" || strings.HasPrefix(a, "--remote=") {
			return cliTUIProcess{}, false
		}
	}
	cwd = cliLaunchDirectory(cwd, argv[1:])
	if localuser.Image(pid) != image {
		return cliTUIProcess{}, false
	}
	// /proc paths can refer to a different process after PID reuse.
	end, currentTTY := linuxProcessIdentity(proc)
	if !end.Equal(started) || currentTTY != tty {
		return cliTUIProcess{}, false
	}
	return cliTUIProcess{PID: int(pid), Cwd: cwd, Created: started, ResumeID: cliResumeID(argv[1:])}, true
}

func linuxTerminalInput(path string, tty uint32, device unix.Stat_t) bool {
	if tty == 0 || device.Mode&unix.S_IFMT != unix.S_IFCHR {
		return false
	}
	// /dev/tty resolves to the caller's controlling terminal, with its own device number.
	if path == "/dev/tty" {
		return true
	}
	if !strings.HasPrefix(path, "/dev/pts/") && !strings.HasPrefix(path, "/dev/tty") {
		return false
	}
	return uint64(tty) == device.Rdev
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
	started, _ := linuxProcessIdentity(proc)
	return started, !started.IsZero()
}

func linuxProcessIdentity(proc string) (time.Time, uint32) {
	raw, err := os.ReadFile(filepath.Join(proc, "stat"))
	if err != nil {
		return time.Time{}, 0
	}
	last := strings.LastIndex(string(raw), ") ")
	if last < 0 {
		return time.Time{}, 0
	}
	fields := strings.Fields(string(raw[last+2:]))
	if len(fields) < 20 || fields[0] == "Z" || fields[0] == "X" {
		return time.Time{}, 0
	}
	// Field 7 is the signed kernel encoding of the controlling device.
	tty, err := strconv.ParseInt(fields[4], 10, 32)
	if err != nil {
		return time.Time{}, 0
	}
	// Field 22 is in USER_HZ ticks since boot (100 on Linux amd64/arm64).
	ticks, err := strconv.ParseInt(fields[19], 10, 64)
	boot := linuxBootEpoch()
	if err != nil || ticks < 0 || boot.IsZero() {
		return time.Time{}, 0
	}
	return boot.Add(time.Duration(ticks) * (time.Second / 100)), uint32(tty)
}
