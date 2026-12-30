//go:build linux || windows

package service

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

// Hold a real file descriptor in a child. The catalog must stop admitting
// the thread when it closes even though the process and old file still exist.
func TestWriterFileProcess(t *testing.T) {
	path := os.Getenv("FILO_TEST_WRITER_PATH")
	if path == "" {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println("ready")
	_, _ = io.CopyN(io.Discard, os.Stdin, 1)
	_ = f.Close()
	fmt.Println("closed")
	_, _ = io.Copy(io.Discard, os.Stdin)
}
func TestWriterRequiresLiveOwnerExactScopeAndNativeUserThread(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	id := "11111111-2222-4333-8444-555555555555"
	lock := writerLock(home, id)
	if err := os.Mkdir(filepath.Dir(lock), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lock, nil, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(home, "state_5.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	run := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	run(`CREATE TABLE threads(id TEXT PRIMARY KEY,name,title,cwd,updated_at,archived,rollout_path,model,reasoning_effort,
 source,originator,thread_source,agent_path,attached_thread_parent_id,tokens_used,first_user_message,preview,has_user_event)`)
	run(`INSERT INTO threads VALUES(?,NULL,'fixture','work',42,0,'','m','low','cli','codex-tui','user',NULL,NULL,0,'','',0)`, id)
	run(`INSERT INTO threads SELECT '00000000-1111-4222-8333-444444444444',NULL,'closed','work',99,0,'','m','low','cli','codex-tui','user',NULL,NULL,10,'','',1`)
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWriterFileProcess$")
	child.Env = append(os.Environ(), "FILO_TEST_WRITER_PATH="+lock)
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = input.Close(); _ = child.Wait() }()
	scan := bufio.NewScanner(out)
	if !scan.Scan() || scan.Text() != "ready" {
		t.Fatal("test owner did not start")
	}
	s, _ := newCLIControlledFixture(t)
	s.sharedFactory = &cliSharedFactory{home: func(context.Context) (string, error) { return home, nil }}
	pid := uint32(child.Process.Pid)
	stamp := uint64(43)
	other, err := os.Open(lock)
	if err != nil {
		t.Fatal(err)
	}
	owners := map[uint32]uint64{pid: stamp, uint32(os.Getpid()): 17}
	if len(observedLocks(ctx, home, "one", owners)) != 0 {
		t.Fatal("ambiguous owner of the same open file")
	}
	if err = other.Close(); err != nil {
		t.Fatal(err)
	}
	if rows := observedLocks(ctx, home, "one", map[uint32]uint64{pid: stamp, 0: 0}); len(rows) != 1 || rows[id].pid != pid {
		t.Fatal("unique holder missing from new probe")
	}
	s.writers.owners = func(context.Context) map[uint32]uint64 { return map[uint32]uint64{pid: stamp} }
	rows := func() []protocol.Session { return s.writerRows(ctx, nil) }
	if live := rows(); len(live) != 1 || live[0].ID != id || live[0].Access == nil || live[0].Access.Capabilities.IdleSend {
		t.Fatal("empty terminal with proven writer must be visible read-only")
	}
	run("UPDATE threads SET tokens_used=3,originator='Codex Desktop' WHERE id=?", id)
	if len(rows()) != 0 {
		t.Fatal("desktop thread leaked")
	}
	run("UPDATE threads SET originator='codex-tui',agent_path='subagent' WHERE id=?", id)
	if len(rows()) != 0 {
		t.Fatal("child thread leaked")
	}
	run("UPDATE threads SET agent_path=NULL WHERE id=?", id)
	got := rows()
	if len(got) != 1 || got[0].ID != id || got[0].Access == nil {
		t.Fatalf("unexpected rows: %+v", got)
	}
	a := *got[0].Access
	if a.Capabilities.IdleSend || a.Capabilities.Stop || a.Capabilities.Uploads || !a.Capabilities.History || !a.Capabilities.Live {
		t.Fatal("observation acquired controls")
	}
	if s.ValidateAccess(ctx, id, a.Binding) != nil {
		t.Fatal("rejected live writer")
	}
	other, err = os.Open(lock)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	s.writers.owners = func(context.Context) map[uint32]uint64 { return owners }
	if s.ValidateAccess(ctx, id, a.Binding) == nil {
		t.Fatal("competing owner retained grant between reads")
	}
	if err = other.Close(); err != nil {
		t.Fatal(err)
	}
	s.writers.owners = func(context.Context) map[uint32]uint64 { return map[uint32]uint64{pid: stamp} }
	if _, err := s.writerAccess(ctx, id, "other"); err == nil {
		t.Fatal("cross-scope writer")
	}
	if _, err := s.Send(protocol.WithAccessBinding(ctx, a.Binding), id, "message", "nonce"); err == nil {
		t.Fatal("observer accepted send")
	}
	stamp++
	if s.ValidateAccess(ctx, id, a.Binding) == nil {
		t.Fatal("PID reuse kept the grant")
	}
	stamp--
	if _, err := input.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if !scan.Scan() || scan.Text() != "closed" {
		t.Fatal("test owner did not close")
	}
	if s.ValidateAccess(ctx, id, a.Binding) == nil || len(rows()) != 0 || s.writers.admitted(id) {
		t.Fatal("closed writer retained")
	}
}
