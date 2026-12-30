package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestCLIRecordOwnerBoundToProcessToken(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sid, image := user.User.Sid.String(), filepath.Base(path)
	process := windows.CurrentProcess()
	if !processMatches(process, sid, image) || processMatches(process, "S-1-0-0", image) || processMatches(process, sid, "other.exe") {
		t.Fatal("owner and image must both match the test process")
	}
}

func TestCLIRecordRequiresLiveKernelStampOrManagedProof(t *testing.T) {
	const start = cliFiletimeToUnixOffset + 123456789
	for _, test := range []struct {
		name            string
		remote          bool
		local, broker   uint64
		want, askBroker bool
	}{
		{"same-user", false, start, 0, true, false},
		{"same-user-injected", true, start, 0, true, false},
		{"reused-pid", true, start + 1, start, false, false},
		{"managed-elevated", true, 0, start, true, true},
		{"stale-elevated", true, 0, start + 1, false, true},
		{"unmanaged", false, 0, start, false, false},
		{"no-owner", true, 0, 0, false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := cliTUIProcess{PID: 123, Created: cliKernelBirth(start), Recorded: true, Remote: test.remote}
			asked := false
			rows := verifiedWindowsLaunches(context.Background(), []cliTUIProcess{r}, func(pid uint32) uint64 {
				if pid != 123 {
					t.Fatal("looked up another PID")
				}
				return test.local
			}, func() map[uint32]uint64 {
				asked = true
				return map[uint32]uint64{123: test.broker}
			})
			if (len(rows) == 1) != test.want || asked != test.askBroker {
				t.Fatalf("accepted=%v broker=%v", len(rows) == 1, asked)
			}
		})
	}
}

func TestCLIRecordStaleLaunchCannotShadowLiveProof(t *testing.T) {
	const start = cliFiletimeToUnixOffset + 123456789
	rows := []cliTUIProcess{
		{PID: 123, Created: cliKernelBirth(start - 1), Recorded: true, Remote: true},
		{PID: 123, Created: cliKernelBirth(start), Recorded: true, Remote: true},
	}
	got := verifiedWindowsLaunches(context.Background(), rows, func(uint32) uint64 { return 0 },
		func() map[uint32]uint64 { return map[uint32]uint64{123: start} })
	if len(got) != 1 || !got[0].Created.Equal(cliKernelBirth(start)) {
		t.Fatal("previous PID allocation shadowed a verified successor")
	}
}
