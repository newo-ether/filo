package service

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/localuser"
	"golang.org/x/sys/unix"
)

// A private controlling PTY exercises the same kernel boundary as an SSH
// login or tmux pane. Only our isolated fixture receives the interrupt.
func TestCLIPTYTerminalSurvivesIdleAndLosesOwnershipOnInterrupt(t *testing.T) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("pseudoterminals unavailable: %v", err)
	}
	defer master.Close()
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	index, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", index), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cwd := t.TempDir()
	image := filepath.Join(cwd, "codex")
	data, err := os.ReadFile("/bin/cat")
	if err != nil {
		t.Skipf("fixture binary unavailable: %v", err)
	}
	if err := os.WriteFile(image, data, 0700); err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(ctx, image)
	child.Dir = cwd
	child.Stdin, child.Stdout, child.Stderr = slave, slave, slave
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if child.ProcessState == nil {
			cancel()
			_ = child.Wait()
		}
	}()
	pid := uint32(child.Process.Pid)
	if localuser.Image(pid) != image {
		t.Fatal("fixture image missing")
	}
	first, ok := linuxTUIProcess(pid, image, false)
	if !ok || first.Cwd != cwd || first.PID != int(pid) {
		t.Fatal("live PTY missing", first)
	}
	second, ok := linuxTUIProcess(pid, image, false)
	if !ok || !sameCLITerminal(first, second) {
		t.Fatal("idle PTY lost identity")
	}
	if _, err := master.Write([]byte{3}); err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err == nil || ctx.Err() != nil || child.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGINT {
		t.Fatal("expected PTY interrupt", err)
	}
	if _, ok := linuxTUIProcess(pid, image, false); ok {
		t.Fatal("terminal survived process exit")
	}
}
