package service

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/newo-ether/filo/internal/localuser"
	"github.com/newo-ether/filo/internal/protocol"
	"golang.org/x/sys/unix"
)

// API-key-only agy sessions can remain standalone. Identify an attached
// terminal from its kernel-held lock, never by enumerating saved conversations.
type gravityTerminal struct {
	root, id, descriptor string
	pid                  uint32
	key                  string
}

func (t gravityTerminal) identity() string { return t.key }

func terminalBirth(pid uint32) string {
	if filepath.Base(localuser.Image(pid)) != gravityTerminalImage {
		return ""
	}
	dir := localuser.Proc(pid)
	in, err := os.Readlink(filepath.Join(dir, "fd", "0"))
	if err != nil || !strings.HasPrefix(in, "/dev/pts/") && !strings.HasPrefix(in, "/dev/tty") {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(dir, "stat"))
	stop := bytes.LastIndex(data, []byte(") "))
	if err != nil || stop < 0 {
		return ""
	}
	fields := strings.Fields(string(data[stop+2:]))
	// Check tty_nr and bind to the kernel process start time. A running task may be job-controlled,
	// but a detached background daemon is not a terminal.
	if len(fields) < 20 || fields[4] == "0" || fields[0] == "Z" || fields[0] == "X" {
		return ""
	}
	return fmt.Sprintf("%d/%s/%s", pid, fields[19], fields[4])
}

func ownsGravityLock(data []byte, pid uint32, st *unix.Stat_t) bool {
	device := fmt.Sprintf("%02x:%02x:%d", unix.Major(uint64(st.Dev)), unix.Minor(uint64(st.Dev)), st.Ino)
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) == 9 && f[0] == "lock:" && f[2] == "FLOCK" && f[3] == "ADVISORY" && f[4] == "WRITE" &&
			f[5] == strconv.FormatUint(uint64(pid), 10) && f[6] == device && f[7] == "0" && f[8] == "EOF" {
			return true
		}
	}
	return false
}

func (t gravityTerminal) verify(birth string) string {
	if birth == "" || !uuidPattern.MatchString(t.id) {
		return ""
	}
	path := filepath.Join("presence", t.id+".lock")
	lock, err := localuser.OpenPrivateIn(t.root, path)
	if err != nil {
		return ""
	}
	defer lock.Close()
	var st unix.Stat_t
	if unix.Fstat(int(lock.Fd()), &st) != nil {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(localuser.Proc(t.pid), "fdinfo", t.descriptor))
	if err != nil || !ownsGravityLock(data, t.pid, &st) {
		return ""
	}
	return providerIdentity(t.root, t.id, birth, t.descriptor, fmt.Sprint(st.Dev, st.Ino, st.Ctim))
}

func (t gravityTerminal) open() (*os.File, error) {
	// A live terminal can acquire its presence lock before creating a log.
	// Keep permission, link and ownership failures distinct from absence.
	f, err := localuser.OpenPrivateIn(t.root, filepath.Join("brain", t.id, ".system_generated", "logs", "transcript.jsonl"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, protocol.ErrSessionGone
	}
	return f, nil
}

func (t gravityTerminal) row(birth string) (gravityRow, bool) {
	t.key = t.verify(birth)
	if t.key == "" {
		return gravityRow{}, false
	}
	f, err := t.open()
	if err != nil {
		return gravityRow{}, false
	}
	summary := gravitySummary{TrajectoryID: t.key}
	if f != nil {
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return gravityRow{}, false
		}
		summary.LastModifiedTime = info.ModTime()
		summary.Summary = gravityTranscriptTitle(f)
	}
	if t.verify(terminalBirth(t.pid)) != t.key {
		return gravityRow{}, false
	}
	return gravityRow{id: t.id, observer: t, gravitySummary: summary}, true
}

func (p *gravityProvider) terminalDirectory() bool {
	return localuser.PrivateDir(filepath.Join(p.dir, "presence"))
}

func (p *gravityProvider) addTerminals(ctx context.Context, d *gravityDirectory, seen map[string]bool) error {
	if !p.terminalDirectory() {
		return nil
	}
	owners := make(map[uint32]bool)
	for _, h := range d.hosts {
		owners[h.pid] = true
	}
	excess := false
	localuser.Visit(gravityTerminalImage, func(pid uint32, _ string) bool {
		if ctx.Err() != nil {
			return true
		}
		if owners[pid] {
			return false
		}
		birth := terminalBirth(pid)
		if birth == "" {
			return false
		}
		localuser.OwnsFD(pid, func(fd string) bool {
			if ctx.Err() != nil {
				return true
			}
			path, err := os.Readlink(fd)
			if err != nil || filepath.Dir(path) != filepath.Join(p.dir, "presence") || !strings.HasSuffix(path, ".lock") {
				return false
			}
			id := strings.TrimSuffix(filepath.Base(path), ".lock")
			t := gravityTerminal{root: p.dir, id: id, pid: pid, descriptor: filepath.Base(fd)}
			row, ok := t.row(birth)
			if !ok {
				return false
			}
			if seen[id] {
				// The same native lock observed twice is not an independent owner.
				if old, ok := d.rows[id].observer.(gravityTerminal); ok && old.pid == pid {
					return false
				}
				delete(d.rows, id)
				return false
			}
			if len(seen) >= 128 {
				excess = true
				return true
			}
			seen[id] = true
			d.rows[id] = row
			return false
		})
		return excess
	})
	if excess {
		return sourceUnsupported()
	}
	return ctx.Err()
}
