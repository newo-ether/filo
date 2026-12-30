package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

func relayStart(req int, id string) ([]byte, []byte) {
	return []byte(fmt.Sprintf("{\"method\":\"thread/resume\",\"id\":%d,\"params\":{\"threadId\":%q}}", req, id)),
		[]byte(fmt.Sprintf("{\"id\":%d,\"result\":{\"thread\":{\"id\":%q,\"threadSource\":\"user\"}}}", req, id))
}

func TestCLIRelayRecognizesResumedThreadsWithoutTurns(t *testing.T) {
	s, f, live := terminalSession(t)
	p := (*live)[0]
	(*live)[0].Remote = true
	attachOldCLIThread(f, resumedCLI, p.Cwd)
	book := new(cliRelaySelections)
	f.factory.tui = book.observe(f.factory.tui)
	r := &cliRelay{book: book, pid: p.PID, connected: p.Created.Add(time.Second)}
	defer r.close()
	a1, a2 := relayStart(10, taskSessionsTaskID)
	b1, b2 := relayStart(11, resumedCLI)
	r.request(a1)
	r.response(a2)
	first := expectTerminal(t, s, taskSessionsTaskID)
	prepared, err := s.sharedContext(protocol.WithAccessBinding(t.Context(), first.Access.Binding), first.ID)
	if err != nil {
		t.Fatal(err)
	}
	r.request(b1)
	if protocol.ValidateScope(prepared) == nil {
		t.Fatal("pending selection retained old authority")
	}
	r.response(a2)
	if _, err := s.Access(t.Context(), first.ID); err == nil {
		t.Fatal("out-of-order response acquired a grant")
	}
	r.response(b2)
	b := expectTerminal(t, s, resumedCLI)
	r.request(a1)
	r.response(a2)
	if s.ValidateAccess(t.Context(), resumedCLI, b.Access.Binding) == nil {
		t.Fatal("lost owner still authorized")
	}
	again := expectTerminal(t, s, first.ID)
	if first.Access.Binding == again.Access.Binding {
		t.Fatal("return to the same ID restored an old grant")
	}
	r.close()
	if page, err := s.List(t.Context(), ""); err != nil || len(page.Sessions) != 0 {
		t.Fatal("socket closed without daemon exit", page, err)
	}
}

func TestCLIRelayIdentityAndFailureIsolation(t *testing.T) {
	book := new(cliRelaySelections)
	now := time.Now()
	probe := cliTUIProcess{Remote: true, PID: 14, Created: now.Add(-time.Hour), Cwd: "work"}
	live := book.observe(func(context.Context) ([]cliTUIProcess, error) { return []cliTUIProcess{probe}, nil })
	check := func(want string) {
		t.Helper()
		rows, err := live(t.Context())
		if err != nil || want == "" && len(rows) != 0 || want != "" && (len(rows) != 1 || rows[0].selection.id != want) {
			t.Fatal("incorrect relay selection", rows, err)
		}
	}
	old := &cliRelay{book: book, pid: probe.PID, connected: now}
	next := &cliRelay{book: book, pid: probe.PID, connected: now.Add(time.Second)}
	defer next.close()
	a1, a2 := relayStart(1, taskSessionsTaskID)
	b1, b2 := relayStart(2, resumedCLI)
	old.request(a1)
	next.request(b1)
	old.response(a2)
	old.close()
	check("")
	next.response(b2)
	check(resumedCLI)
	next.request(a1)
	next.response([]byte("{\"id\":1,\"error\":{\"code\":-1}}"))
	check(resumedCLI)
	next.request([]byte("{\"method\":\"thread/read\",\"id\":1,\"params\":{\"threadId\":\"irrelevant\"}}"))
	next.response(a2)
	check(resumedCLI)
	next.request([]byte("{\"method\":\"thread/start\",\"id\":\"first\"}"))
	next.response([]byte(fmt.Sprintf("{\"id\":\"first\",\"result\":{\"thread\":{\"id\":%q}}}", taskSessionsTaskID)))
	check(taskSessionsTaskID)
	next.request(b1)
	next.response([]byte(fmt.Sprintf("{\"id\":2,\"result\":{\"thread\":{\"id\":%q}}}", taskSessionsTaskID)))
	check("")
	next.request(b1)
	next.response(b2)
	check(resumedCLI)
	probe.Created = now.Add(2 * time.Second)
	check("")
	probe.Remote = false
	if rows, err := live(t.Context()); err != nil || len(rows) != 1 || rows[0].selection.epoch != 0 {
		t.Fatal("ordinary UDS path changed", rows, err)
	}
}

func TestCLIRelayOverlappingSelectionNeverRestoresStaleID(t *testing.T) {
	book := new(cliRelaySelections)
	r := &cliRelay{book: book, pid: 16, connected: time.Now()}
	a, ar := relayStart(1, taskSessionsTaskID)
	b, br := relayStart(2, resumedCLI)
	c, _ := relayStart(3, "22222222-2222-4222-8222-222222222222")
	r.request(a)
	r.response(ar)
	r.request(b)
	r.request(c)
	r.response(br)
	r.response([]byte("{\"id\":3,\"error\":{\"code\":-1}}"))
	if r.selection.id != "" {
		t.Fatal("unresolved switch regranted stale thread")
	}
	r.request(b)
	r.response(br)
	if r.selection.id != resumedCLI {
		t.Fatal("fresh receipt ignored")
	}
	r.close()
}

func TestCLIRelayReplacedSocketCannotReclaimTerminal(t *testing.T) {
	b := new(cliRelaySelections)
	first := &cliRelay{book: b, pid: 15, connected: time.Unix(1, 0)}
	next := &cliRelay{book: b, pid: 15, connected: time.Unix(2, 0)}
	req, ack := relayStart(1, taskSessionsTaskID)
	first.request(req)
	first.response(ack)
	next.request(req)
	next.response(ack)
	next.close()
	first.request(req)
	first.response(ack)
	if b.current[15] != nil {
		t.Fatal("superseded connection retained authority")
	}
	first.close()
}
