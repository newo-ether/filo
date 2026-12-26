package service

import (
	"context"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

type nativeAnswerFixture struct{ *adapterFixture }

func (f nativeAnswerFixture) Answer(ctx context.Context, id string, body map[string]any) error {
	return f.dispatch(ctx, id)
}

func TestEncryptedDesktopQuestionNeedsCurrentGrant(t *testing.T) {
	native := newAdapterFixture()
	adapter := fixtureAdapter(codexDesktopSource, native, nil)
	adapter.Origin = "desktop"
	adapter.Sessions = nativeAnswerFixture{native}
	_, base, client := encryptedAdapterServer(t, []Adapter{adapter}, nil)
	binding := fixtureBinding(t, client, base, codexDesktopSource)
	path := base + "/v1/adapters/" + codexDesktopSource + "/sessions/" + payloadSession + "/answer"
	body := map[string]any{"requestId": "question", "turnId": "turn", "answers": map[string][]string{"key": {"answer"}}, "accessBinding": binding}
	if status, data := adapterRequest(t, client, "POST", path, body, nil); status != 200 {
		t.Fatalf("answer %d %s", status, data)
	}
	native.rotate("scope_a", "new")
	if status, _ := adapterRequest(t, client, "POST", path, body, nil); status < 400 || native.dispatches != 1 {
		t.Fatal("accepted rotated binding")
	}
}

type busyTaskFactory struct{ TaskSessionsFactory }

func (f busyTaskFactory) Follow(context.Context, string) (TaskSessionsConnection, error) {
	return nil, CodexRpcError("thread already has an active writer", -32600)
}

func TestDesktopWriterConflictPreservesHistoryWithoutSend(t *testing.T) {
	fixture := newTaskSessionsFixture(t)
	s := fixture.sessions
	s.factory = busyTaskFactory{s.factory}
	page, err := s.Read(context.Background(), taskSessionsTaskID, "cursor", true, nil)
	if err != nil || page.NextCursor == nil || *page.NextCursor != "native-cursor" {
		t.Fatalf("read %v", err)
	}
	if fixture.peer.totalCalls() != 0 {
		t.Fatal("competing operation on native owner")
	}
}

type cliPromptFixture struct {
	nativeAnswerFixture
	controls bool
}

func (f *cliPromptFixture) Access(ctx context.Context, id string) (protocol.SessionAccess, error) {
	grant, err := f.adapterFixture.Access(ctx, id)
	grant.Capabilities.CodexControls = f.controls
	return grant, err
}

func (f *cliPromptFixture) DesktopControl(ctx context.Context, id, action string, body map[string]any) error {
	return f.dispatch(ctx, id)
}

func TestCLICodexControlsNeedCurrentSessionGrant(t *testing.T) {
	native := newAdapterFixture()
	adapter := fixtureAdapter(codexCLISource, native, nil)
	adapter.Capabilities.CodexControls = true
	surface := &cliPromptFixture{nativeAnswerFixture{native}, false}
	adapter.Sessions = surface
	_, base, client := encryptedAdapterServer(t, []Adapter{adapter}, nil)
	binding := fixtureBinding(t, client, base, codexCLISource)
	for _, enabled := range []bool{false, true} {
		surface.controls = enabled
		for action, body := range map[string]map[string]any{
			"compact":    {},
			"permission": {"mode": "ask"},
			"answer":     {"turnId": "turn", "requestId": "q", "answers": map[string][]string{"key": {"yes"}}},
		} {
			body["accessBinding"] = binding
			status, data := adapterRequest(t, client, "POST", base+"/v1/adapters/codex-cli/sessions/"+payloadSession+"/"+action, body, nil)
			if (status == 200) != enabled {
				t.Fatalf("%s enabled=%v got %d %s", action, enabled, status, data)
			}
		}
	}
	if native.dispatches != 3 {
		t.Fatalf("wrong dispatch count %d", native.dispatches)
	}
}

func TestObservedClaudeStatusesDoNotStartExecutionOrReadHistory(t *testing.T) {
	observer := &sourceMutationNative{adapterFixture: newAdapterFixture()}
	surface, err := NewClaudeExecutorSessions(ClaudeExecutorOptions{
		Directory: t.TempDir(), Workspace: t.TempDir(), NativeScopeID: "claude_scope",
		ReadOnly: observer, Launch: func(string) error { t.Fatal("started executor"); return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer surface.Close()
	rows, err := surface.Statuses(context.Background(), []string{"observed"})
	if err != nil || len(rows) != 1 || rows[0].ID != "observed" || rows[0].Status == nil || *rows[0].Status != "active" || observer.accessCalls != 0 {
		t.Fatalf("incorrect projection %v %v", rows, err)
	}
	if _, err := surface.Statuses(context.Background(), make([]string, 13)); err == nil {
		t.Fatal("unbounded status request")
	}
}
