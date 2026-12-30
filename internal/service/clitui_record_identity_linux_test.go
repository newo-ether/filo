package service

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestCLIRecordLinuxControllingTerminal(t *testing.T) {
	for _, test := range []struct {
		name, path string
		tty        uint32
		device     uint64
		want       bool
	}{
		{"tmux", "/dev/pts/5", 34821, 34821, true},
		{"ssh-pty", "/dev/pts/6", 34822, 34822, true},
		{"console", "/dev/tty2", 1026, 1026, true},
		{"controlling-alias", "/dev/tty", 34822, 1280, true},
		{"detached", "/dev/pts/6", 0, 34822, false},
		{"unrelated-pty", "/dev/pts/6", 34821, 34822, false},
		{"stdin-redirect", "/dev/null", 34821, 259, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			device := unix.Stat_t{Mode: unix.S_IFCHR, Rdev: test.device}
			if linuxTerminalInput(test.path, test.tty, device) != test.want {
				t.Fatalf("unexpected acceptance for %s", test.name)
			}
			device.Mode = unix.S_IFREG
			if linuxTerminalInput(test.path, test.tty, device) {
				t.Fatal("regular file acquired terminal identity")
			}
		})
	}
}

func TestCLIRecordLinuxRechecksKernelBirthAndState(t *testing.T) {
	proc := t.TempDir()
	write := func(state, ticks string) {
		data := "123 (codex ) embedded) " + state + " 0 0 0 34821 0 0 0 0 0 0 0 0 0 0 0 0 0 0 " + ticks
		if err := os.WriteFile(filepath.Join(proc, "stat"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("S", "100")
	start, tty := linuxProcessIdentity(proc)
	if start.IsZero() || tty != 34821 {
		t.Fatal("valid terminal rejected")
	}
	write("T", "101")
	next, _ := linuxProcessIdentity(proc)
	if next.IsZero() || start.Equal(next) {
		t.Fatal("job-controlled successor lost its distinct kernel start")
	}
	for _, state := range []string{"Z", "X"} {
		write(state, "100")
		if dead, _ := linuxProcessIdentity(proc); !dead.IsZero() {
			t.Fatal("exited process retained terminal identity")
		}
	}
}
