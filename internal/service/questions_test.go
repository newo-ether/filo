package service

import (
	"context"
	"testing"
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
