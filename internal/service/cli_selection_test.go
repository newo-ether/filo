package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

const resumedCLI = "77777777-7777-4777-8777-777777777777"

func attachOldCLIThread(f *cliDaemonFixture, id, workspace string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	old := daemonThread(id, nil, "idle").(map[string]any)
	old["createdAt"], old["updatedAt"], old["cwd"] = 5, 10, workspace
	old["source"], old["threadSource"], old["preview"] = "cli", "user", "existing"
	f.threads[id] = old
	f.loaded = append(f.loaded, id)
}

func expectTerminal(t *testing.T, s *CLIControlledSessions, id string) protocol.Session {
	t.Helper()
	p, err := s.List(t.Context(), "")
	if err != nil || len(p.Sessions) != 1 || p.Sessions[0].ID != id || p.Sessions[0].Access == nil {
		t.Fatalf("wanted only %s, got %+v %v", id, p, err)
	}
	return p.Sessions[0]
}

func TestCLIResumeOlderLoadedConversationRequiresNoNewTurn(t *testing.T) {
	s, f, live := terminalSession(t)
	row := expectTerminal(t, s, taskSessionsTaskID)
	old := protocol.WithAccessBinding(t.Context(), row.Access.Binding)
	attachOldCLIThread(f, resumedCLI, (*live)[0].Cwd)
	if _, err := s.sharedContext(old, row.ID); err == nil {
		t.Error("selection changed but old action was still admitted")
	}
	selected := expectTerminal(t, s, resumedCLI)
	if selected.UpdatedAt != 10 {
		t.Fatal("selection modified message time")
	}
	if again := expectTerminal(t, s, resumedCLI); again.Access.Binding != selected.Access.Binding {
		t.Fatal("idle prompt lost its live binding")
	}
	*live = nil
	if _, err := s.Access(t.Context(), resumedCLI); err == nil {
		t.Fatal("exited terminal retained access")
	}
	if page, err := s.List(t.Context(), ""); err != nil || len(page.Sessions) != 0 {
		t.Fatal("daemon kept exit alive", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	// List subscribes only after Follow rechecks a loaded terminal. There is
	// one subscription per selected thread and no new request on exit.
	if len(f.subscriptions) != 2 || f.subscriptions[0] != row.ID || f.subscriptions[1] != resumedCLI {
		t.Fatal(f.subscriptions)
	}
	for _, m := range f.methods {
		if m == "thread/start" || m == "turn/start" || m == "turn/steer" {
			t.Fatalf("observation wrote %s", m)
		}
	}
}

func tuiMarker(t *testing.T, home, id string, at time.Time) {
	t.Helper()
	dir := filepath.Join(home, "tui-thread-reference-capabilities")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, id)
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestCLIResumeSameLoadedSetRotatesOldAuthority(t *testing.T) {
	s, f, live := terminalSession(t)
	home := t.TempDir()
	f.factory.home = func(context.Context) (string, error) { return home, nil }
	attachOldCLIThread(f, resumedCLI, (*live)[0].Cwd)
	tuiMarker(t, home, resumedCLI, time.Unix(50, 0))
	a := expectTerminal(t, s, taskSessionsTaskID)
	grant, err := s.sharedContext(protocol.WithAccessBinding(t.Context(), a.Access.Binding), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	tuiMarker(t, home, resumedCLI, time.Unix(150, 0))
	if err := protocol.ValidateScope(grant); err == nil {
		t.Error("a switched after preparation still passed the final dispatch fence")
	}
	b := expectTerminal(t, s, resumedCLI)
	tuiMarker(t, home, taskSessionsTaskID, time.Unix(170, 0))
	if _, err := s.Access(t.Context(), b.ID); err == nil {
		t.Error("switched thread still readable")
	}
	again := expectTerminal(t, s, taskSessionsTaskID)
	if again.Access.Binding == a.Access.Binding {
		t.Fatal("A -> B -> A revived the stale grant")
	}
	(*live)[0].Created = time.Unix(250, 0)
	if p, err := s.List(t.Context(), ""); err != nil || len(p.Sessions) > 0 {
		t.Fatal("previous launch marker revived old threads", p, err)
	}
}

func TestCLIResumeColdStartAndCrossWorkspace(t *testing.T) {
	s, f, live := terminalSession(t)
	home := t.TempDir()
	f.factory.home = func(context.Context) (string, error) { return home, nil }
	attachOldCLIThread(f, resumedCLI, (*live)[0].Cwd)
	other := "22222222-2222-4222-8222-222222222222"
	attachOldCLIThread(f, other, "another-project")
	tuiMarker(t, home, resumedCLI, time.Unix(182, 0))
	tuiMarker(t, home, other, time.Unix(183, 0))
	expectTerminal(t, s, resumedCLI)
}

func TestCLIResumeAfterPreparationRejectsStaleCommand(t *testing.T) {
	s, daemon, owners := terminalSession(t)
	row := expectTerminal(t, s, taskSessionsTaskID)
	prepared, err := s.sharedContext(protocol.WithAccessBinding(t.Context(), row.Access.Binding), row.ID)
	if err != nil {
		t.Fatal(err)
	}
	attachOldCLIThread(daemon, resumedCLI, (*owners)[0].Cwd)
	if protocol.ValidateScope(prepared) == nil {
		t.Fatal("different loaded IDs between preparation and final dispatch")
	}
	expectTerminal(t, s, resumedCLI)
}

func TestCLIResumeSameDirectoryDoesNotStealRelaySelection(t *testing.T) {
	home := t.TempDir()
	a := cliTUIProcess{PID: 42, Cwd: "project", Created: time.Unix(100, 0)}
	b := cliTUIProcess{PID: 43, Cwd: "project", Created: time.Unix(110, 0), Remote: true, selection: cliSelection{id: resumedCLI, epoch: 1}}
	first := cliDaemonThread{ID: taskSessionsTaskID, Cwd: a.Cwd, CreatedAt: time.Unix(103, 0), UpdatedAt: time.Unix(125, 0)}
	second := cliDaemonThread{ID: resumedCLI, Cwd: a.Cwd, nativeCLI: true, CreatedAt: time.Unix(4, 0), UpdatedAt: time.Unix(5, 0)}
	tuiMarker(t, home, resumedCLI, time.Unix(131, 0))
	seen := observeCLITerminals(nil, home, []string{first.ID, second.ID}, []cliDaemonThread{first, second}, []cliTUIProcess{a, b})
	if len(seen.owners) != 2 || seen.owners[first.ID].PID != a.PID || seen.owners[second.ID].PID != b.PID {
		t.Fatal("cross-terminal ownership", seen.owners)
	}
	after := observeCLITerminals(seen, home, []string{first.ID, second.ID}, []cliDaemonThread{first, second}, []cliTUIProcess{a})
	if len(after.owners) != 1 || after.owners[first.ID].PID != a.PID {
		t.Fatal("stale terminal inherited after exit", after.owners)
	}
}

func TestCLITerminalLaunchModesDoNotInventAnOwner(t *testing.T) {
	id := taskSessionsTaskID
	for _, args := range [][]string{{"-c", "name=value", "resume", "--all", id}, {"--cd=project", "resume", "--model", "model", id}, {"--no-daemon", "resume", id}} {
		if cliResumeID(args) != id {
			t.Fatal("lost explicit owner", args)
		}
	}
	for _, args := range [][]string{{"--", "resume", id}, {"resume", "--last", id}, {"--model", "resume", id}, {"exec", "resume", id}} {
		if cliResumeID(args) != "" {
			t.Fatal("non-owner argument admitted", args)
		}
	}
	if InteractiveCodexArgs([]string{"--no-daemon"}) || !interactiveTerminalArgs([]string{"--no-daemon"}, true) || interactiveTerminalArgs([]string{"--no-daemon", "exec"}, true) {
		t.Fatal("mixed writer and daemon launches")
	}
}

func TestCLIResumeAfterEmptyLoadedList(t *testing.T) {
	s, f, live := terminalSession(t)
	f.loaded = nil
	if p, err := s.List(t.Context(), ""); err != nil || len(p.Sessions) != 0 {
		t.Fatal("no native session was selected", err)
	}
	attachOldCLIThread(f, resumedCLI, (*live)[0].Cwd)
	row := expectTerminal(t, s, resumedCLI)
	if row.UpdatedAt != 10 {
		t.Fatal("restoration rewrote message time")
	}
}

func TestCLIResumeAmbiguousSwitchStaysUnbound(t *testing.T) {
	s, f, live := terminalSession(t)
	first := expectTerminal(t, s, taskSessionsTaskID)
	attachOldCLIThread(f, resumedCLI, (*live)[0].Cwd)
	attachOldCLIThread(f, "22222222-2222-4222-8222-222222222222", (*live)[0].Cwd)
	for i := 0; i < 3; i++ {
		if page, err := s.List(t.Context(), ""); err != nil || len(page.Sessions) != 0 {
			t.Fatal("ambiguous switch reused stale admission", i, err)
		}
	}
	if s.ValidateAccess(t.Context(), first.ID, first.Access.Binding) == nil {
		t.Fatal("stale access")
	}
	next := "33333333-3333-4333-8333-333333333333"
	attachOldCLIThread(f, next, (*live)[0].Cwd)
	expectTerminal(t, s, next)
}

func TestCLIResumeCloseDoesNotClaimRecentlyClosedNeighbor(t *testing.T) {
	s, f, live := terminalSession(t)
	expectTerminal(t, s, taskSessionsTaskID)
	p := (*live)[0]
	*live = nil
	if page, err := s.List(t.Context(), ""); err != nil || len(page.Sessions) != 0 {
		t.Fatal("exit", err)
	}
	p.PID++
	p.Created = time.Unix(129, 0)
	*live = []cliTUIProcess{p}
	if page, err := s.List(t.Context(), ""); err != nil || len(page.Sessions) != 0 {
		t.Fatal("old terminal reused in new launch", err)
	}
	attachOldCLIThread(f, resumedCLI, p.Cwd)
	expectTerminal(t, s, resumedCLI)
}

func TestCLIResumeTwoDirectTerminalsCannotUseEachOthersIdentity(t *testing.T) {
	a := cliTUIProcess{PID: 25, Cwd: "project", Created: time.Unix(100, 0), ResumeID: taskSessionsTaskID}
	b := cliTUIProcess{PID: 26, Cwd: "project", Created: time.Unix(110, 0), ResumeID: resumedCLI}
	initial := []cliDaemonThread{
		{ID: a.ResumeID, Cwd: a.Cwd, nativeCLI: true, CreatedAt: time.Unix(7, 0), UpdatedAt: time.Unix(9, 0)},
		{ID: b.ResumeID, Cwd: b.Cwd, nativeCLI: true, CreatedAt: time.Unix(3, 0), UpdatedAt: time.Unix(5, 0)},
	}
	ids := []string{a.ResumeID, b.ResumeID}
	seen := observeCLITerminals(nil, "", ids, initial, []cliTUIProcess{a, b})
	seen = observeCLITerminals(seen, "", ids, initial, []cliTUIProcess{b, a})
	if len(seen.owners) != 2 || seen.owners[a.ResumeID].PID != a.PID || seen.owners[b.ResumeID].PID != b.PID {
		t.Fatal("concurrent resume", seen.owners)
	}
	after := observeCLITerminals(seen, "", ids, initial, []cliTUIProcess{a})
	if len(after.owners) != 1 || after.owners[a.ResumeID].PID != a.PID {
		t.Fatal("terminal exit", after.owners)
	}
	next := "44444444-4444-4444-8444-444444444444"
	rows := append(initial, cliDaemonThread{ID: next, Cwd: a.Cwd, nativeCLI: true, CreatedAt: time.Unix(1, 0), UpdatedAt: time.Unix(2, 0)})
	for i := 0; i < 2; i++ {
		seen = observeCLITerminals(seen, "", append(ids, next), rows, []cliTUIProcess{b, a})
		if len(seen.owners) != 0 {
			t.Fatal("cannot tell which terminal switched", seen.owners)
		}
	}
	b.ResumeID = a.ResumeID
	if got := observeCLITerminals(nil, "", ids, initial, []cliTUIProcess{b, a}); len(got.owners) > 0 {
		t.Fatal("duplicate claim", got.owners)
	}
}

func TestCLIResumeWaitingOnExplicitIDWithoutSourceField(t *testing.T) {
	s, f, live := terminalSession(t)
	(*live)[0].ResumeID = resumedCLI
	f.loaded = nil
	if _, err := s.List(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	attachOldCLIThread(f, resumedCLI, (*live)[0].Cwd)
	delete(f.threads[resumedCLI].(map[string]any), "source")
	expectTerminal(t, s, resumedCLI)
}
