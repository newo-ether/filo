package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestDesktopOwnerLockNeverClaimsWriter(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "thread-writer-locks")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const id = taskSessionsTaskID
	if writerUnavailable(home, id) {
		t.Fatal("absent lock blocked")
	}
	file, err := os.Create(filepath.Join(dir, id+".lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	handle := windows.Handle(file.Fd())
	var overlapped windows.Overlapped
	if err := windows.LockFileEx(handle, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &overlapped); err != nil {
		t.Fatal(err)
	}
	factory := &desktopConnections{home: func(context.Context) (string, error) { return home, nil }}
	task := id
	if _, err := factory.Open(context.Background(), &task); !nativeWriterConflict(err) {
		t.Fatal("busy writer was not refused")
	}
	if err := windows.UnlockFileEx(handle, 0, 1, 0, &overlapped); err != nil {
		t.Fatal(err)
	}
	if writerUnavailable(home, id) {
		t.Fatal("old lock file blocked new idle access")
	}
}
