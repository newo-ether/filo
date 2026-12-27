package service

import (
	"os"
	"strconv"
	"testing"
	"time"
)

func TestLiveTerminalHasStableLinuxIdentity(t *testing.T) {
	proc := "/proc/" + strconv.Itoa(os.Getpid())
	stamp, ok := linuxProcessStart(proc)
	if !ok || stamp.After(time.Now().Add(2*time.Second)) {
		t.Fatal("cannot identify current process")
	}
	original := cliTUIProcess{PID: os.Getpid(), Cwd: "/sandbox/Source", Created: stamp}
	for range 10 {
		later := original
		later.Created, ok = linuxProcessStart(proc)
		if !ok || !sameCLITerminal(original, later) {
			t.Fatal("same terminal lost between catalog and read")
		}
		later.Created = later.Created.Add(time.Second / 100)
		if sameCLITerminal(original, later) {
			t.Fatal("reused pid was accepted")
		}
		later.Created = stamp
		later.Cwd = "/sandbox/source"
		if sameCLITerminal(original, later) {
			t.Fatal("case-distinct project accepted")
		}
	}
}
