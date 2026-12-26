package service

import (
	"context"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

func terminalSession(t *testing.T) (*CLIControlledSessions, *cliDaemonFixture, *[]cliTUIProcess) {
	t.Helper()
	s, _ := newCLIControlledFixture(t)
	f := newCLIDaemonFixture(t)
	owners := []cliTUIProcess{{PID: 17, Created: time.Unix(110, 0), Cwd: "fixture-workspace"}}
	f.factory.tui = func(context.Context) ([]cliTUIProcess, error) { return owners, nil }
	s.sharedFactory = f.factory
	s.shared = NewTaskSessionsWith(cliControlledMetadata{reader: s.reader}, s.TaskSessions.history, f.factory)
	t.Cleanup(s.Close)
	return s, f, &owners
}

func TestCLITerminalExitRevokesDirectAccessWithoutRefresh(t *testing.T) {
	s, f, owners := terminalSession(t)
	ctx := context.Background()
	reader := &sourceReader{SessionAPI: s, scope: s.scope}
	page, err := reader.List(ctx, "")
	if err != nil || len(page.Sessions) != 1 {
		t.Fatal(page, err)
	}
	row := page.Sessions[0]
	if row.Access == nil || !row.Access.Capabilities.Live {
		t.Fatal("live terminal unavailable")
	}
	grant := protocol.WithAccessBinding(ctx, row.Access.Binding)
	// Keep the daemon, its loaded thread and the same PID in another process.
	(*owners)[0].Created = time.Unix(120, 0)
	if _, err := reader.Read(ctx, row.ID, "", true, nil); err == nil {
		t.Fatal("retained first page")
	}
	if _, err := reader.Read(ctx, row.ID, "older", false, nil); err == nil {
		t.Fatal("retained older pages")
	}
	if _, err := reader.Attach(ctx, row.ID); err == nil {
		t.Fatal("retained subscription")
	}
	if _, err := reader.CatalogAccess(ctx, row.ID); err == nil {
		t.Fatal("retained metadata access")
	}
	if err := reader.ValidateAccess(ctx, row.ID, row.Access.Binding); err == nil {
		t.Fatal("retained binding")
	}
	statuses, err := reader.Statuses(ctx, []string{row.ID})
	if err != nil || len(statuses) != 1 || statuses[0].Status != nil || statuses[0].CompletedTurnID != nil {
		t.Fatal(statuses, err)
	}
	if _, err := reader.Send(grant, row.ID, "no", "stale"); err == nil {
		t.Fatal("stale send")
	}
	if err := reader.DesktopControl(grant, row.ID, "compact", nil); err == nil {
		t.Fatal("stale compact")
	}
	fresh, err := reader.List(ctx, "")
	if err != nil || len(fresh.Sessions) != 1 || fresh.Sessions[0].Access.Binding == row.Access.Binding {
		t.Fatal("terminal replacement failed to rotate grant", err)
	}
	if _, err := reader.Send(grant, row.ID, "no", "reopened"); err == nil {
		t.Fatal("stale send crossed into new terminal")
	}
	current := protocol.WithAccessBinding(ctx, fresh.Sessions[0].Access.Binding)
	if err := reader.DesktopControl(current, row.ID, "compact", nil); err != nil {
		t.Fatal(err)
	}
	*owners = nil
	if _, err := reader.Send(current, row.ID, "no", "gone"); err == nil {
		t.Fatal("terminal exit admitted a send")
	}
	empty, err := reader.List(ctx, "")
	if err != nil || len(empty.Sessions) != 0 {
		t.Fatal(empty, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	compact := 0
	for _, method := range f.methods {
		switch method {
		case "thread/compact/start":
			compact++
		case "turn/start", "turn/steer", "thread/start":
			t.Fatal("unowned operation dispatched", method)
		}
	}
	if compact != 1 {
		t.Fatal("wrong compact dispatch count", compact)
	}
}

func TestCLITerminalMustSurvivePreparation(t *testing.T) {
	s, _, owners := terminalSession(t)
	ctx := context.Background()
	page, err := s.List(ctx, "")
	if err != nil || len(page.Sessions) != 1 {
		t.Fatal(page, err)
	}
	row := page.Sessions[0]
	prepared, err := s.sharedContext(protocol.WithAccessBinding(ctx, row.Access.Binding), row.ID)
	if err != nil {
		t.Fatal(err)
	}
	*owners = nil
	if err := protocol.ValidateScope(prepared); err == nil {
		t.Fatal("terminal exited before dispatch")
	}
}

func TestCLITerminalKeepsUserConversationWhenTitleThreadIsNewer(t *testing.T) {
	s, daemon, _ := terminalSession(t)
	for i, id := range []string{"22222222-2222-4222-8222-222222222222", "33333333-3333-4333-8333-333333333333"} {
		task := daemonThread(id, nil, "idle").(map[string]any)
		task["updatedAt"] = float64(130 + i)
		if i == 0 {
			task["threadSource"] = "thread_title"
		} else {
			task["ephemeral"] = true
		}
		daemon.loaded = append(daemon.loaded, id)
		daemon.threads[id] = task
	}
	daemon.threads[taskSessionsTaskID].(map[string]any)["threadSource"] = "user"
	page, err := s.List(context.Background(), "")
	if err != nil || len(page.Sessions) != 1 || page.Sessions[0].ID != taskSessionsTaskID {
		t.Fatalf("background task displaced terminal: %+v %v", page, err)
	}
}

func TestCLIResumeOnlyIdentifiesExplicitLoadedThreadInWorkspace(t *testing.T) {
	id := taskSessionsTaskID
	for _, args := range [][]string{{"resume", id}, {"--remote", "ws://127.0.0.1:1", "--remote-auth-token-env", "ENV", "resume", id}} {
		if cliResumeID(args) != id {
			t.Fatalf("resume ignored: %v", args)
		}
	}
	for _, args := range [][]string{{"ask", "resume", id}, {"--model", "resume", id}, {"resume", "--last"}, {"resume", "title"}, {"exec", "resume", id}} {
		if cliResumeID(args) != "" {
			t.Fatalf("false match: %v", args)
		}
	}
	start := time.Now()
	older := cliDaemonThread{ID: id, Cwd: "project", CreatedAt: start.Add(-time.Hour), UpdatedAt: start.Add(-time.Hour)}
	other := cliDaemonThread{ID: "other", Cwd: "project", CreatedAt: start.Add(-time.Hour), UpdatedAt: start}
	tui := cliTUIProcess{PID: 5, Created: start, Cwd: "project", ResumeID: id}
	owners := cliTUIOwners([]cliDaemonThread{older, other}, []cliTUIProcess{tui}, "")
	if len(owners) != 1 || owners[id].PID != 5 {
		t.Fatal("wrong resumed task", owners)
	}
	tui.Cwd = "other"
	if len(cliTUIOwners([]cliDaemonThread{older}, []cliTUIProcess{tui}, "")) != 0 {
		t.Fatal("cross-workspace resume")
	}
	tui.Cwd = "project"
	other.CreatedAt = start.Add(time.Second)
	other.UpdatedAt = other.CreatedAt
	owners = cliTUIOwners([]cliDaemonThread{older, other}, []cliTUIProcess{tui}, "")
	if len(owners) != 1 || owners["other"].PID != 5 {
		t.Fatal("new task did not replace resume", owners)
	}
}

func TestCLITerminalMovesWithoutPhoneRefresh(t *testing.T) {
	for _, request := range []string{"read", "control"} {
		t.Run(request, func(t *testing.T) {
			s, daemon, _ := terminalSession(t)
			ctx := context.Background()
			first, err := s.List(ctx, "")
			if err != nil || len(first.Sessions) != 1 {
				t.Fatal(first, err)
			}
			row := first.Sessions[0]
			next := "33333333-3333-4333-8333-333333333333"
			task := daemonThread(next, nil, "idle").(map[string]any)
			task["createdAt"], task["updatedAt"] = float64(150), float64(150)
			daemon.mu.Lock()
			daemon.loaded = append(daemon.loaded, next)
			daemon.threads[next] = task
			daemon.mu.Unlock()
			if request == "read" {
				if _, err := s.Read(ctx, row.ID, "", false, nil); err == nil {
					t.Fatal("old conversation survived /new")
				}
			} else {
				if _, err := s.sharedContext(protocol.WithAccessBinding(ctx, row.Access.Binding), row.ID); err == nil {
					t.Fatal("new conversation retained old authority")
				}
			}
			current, err := s.List(ctx, "")
			if err != nil || len(current.Sessions) != 1 || current.Sessions[0].ID != next {
				t.Fatal(current, err)
			}
		})
	}
}

func TestCLIEmptyThreadsDoNotTakePollTimeAsBirth(t *testing.T) {
	poll := time.Unix(1798315810, 0)
	first := cliDaemonThread{ID: "01a2b3f7-e94f-7aaa-aaaa-aaaaaaaaaaaa", Cwd: "project", CreatedAt: poll, UpdatedAt: poll}
	next := cliDaemonThread{ID: "01a2b3f8-d728-7bbb-bbbb-bbbbbbbbbbbb", Cwd: "project", CreatedAt: poll, UpdatedAt: poll}
	for _, l := range []*cliDaemonThread{&first, &next} {
		l.stabilizeEmptyTimes()
	}
	if first.CreatedAt.UnixMilli() != 1798315698511 || next.UpdatedAt.UnixMilli() != 1798315759400 {
		t.Fatal("lost native v7 timestamp", first, next)
	}
	tui := cliTUIProcess{PID: 11, Created: time.Unix(1798315500, 0), Cwd: "project"}
	got := cliTUIOwners([]cliDaemonThread{first, next}, []cliTUIProcess{tui}, "")
	if len(got) != 1 || got[next.ID].PID != tui.PID {
		t.Fatal("older empty thread displaced the new one", got)
	}
	next.UpdatedAt = poll
	next.stabilizeEmptyTimes()
	if !next.UpdatedAt.Equal(poll) {
		t.Fatal("real activity time lost")
	}
}
