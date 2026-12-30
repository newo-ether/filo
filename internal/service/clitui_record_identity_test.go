package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

// The test process is alive but is neither the recorded launch nor a Codex image.
// A non-remote record must never require a gateway connection.
func TestCLIRecordRejectsReusedTestPID(t *testing.T) {
	record := cliTUIProcess{PID: os.Getpid(), Created: time.Unix(1, 0), Cwd: t.TempDir(), Recorded: true}
	if len(verifiedTUIRecords(context.Background(), []cliTUIProcess{record})) != 0 {
		t.Fatal("the heartbeat of an old launch survived PID reuse")
	}
}

func TestCLIRecordPreviousExitCannotRemoveSuccessor(t *testing.T) {
	setTerminalRecordRoot(t, t.TempDir())
	substituteCLITUIProfileLocal(t, t.TempDir())
	previous := BeginCLITUIRecord(os.Getpid(), false)
	next := BeginCLITUIRecord(os.Getpid(), true)
	defer next()
	previous()
	records, err := ReadCLITUIProcesses(time.Now(), func(pid int) bool { return pid == os.Getpid() })
	if err != nil || len(records) != 1 || !records[0].Remote {
		t.Fatalf("successor lost after prior exit, records=%d err=%v", len(records), err)
	}
}

func TestCLIRecordExitDrainsInFlightHeartbeat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launch.json")
	synctest.Test(t, func(t *testing.T) {
		writing, release := make(chan struct{}), make(chan struct{})
		stop := startTUIHeartbeat(cliTUIRecord{}, func(r cliTUIRecord) (string, error) {
			if r.Heartbeat != "" {
				close(writing)
				<-release
			}
			return path, os.WriteFile(path, []byte("fixture"), 0600)
		})
		<-writing // The virtual clock advances to the first heartbeat.
		exited := make(chan struct{})
		go func() {
			stop()
			close(exited)
		}()
		synctest.Wait()
		select {
		case <-exited:
			t.Error("exit returned during a blocked heartbeat")
		default:
		}
		close(release)
		<-exited
		stop()
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("heartbeat survived exit: %v", err)
		}
	})
}
