package service

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

type liveStatusFixture struct {
	snapshotProvider // No Page or Catalog implementation: observation must not load history.
	calls            atomic.Int32
	duplicate        atomic.Bool
}

func (f *liveStatusFixture) Statuses(ctx context.Context, ids []string) ([]protocol.SessionStatus, error) {
	f.calls.Add(1)
	if protocol.NativeScopeID(ctx) != "test-owner" || len(ids) != 2 || ids[1] != "child" {
		return nil, sourceAccessChanged()
	}
	var item protocol.SessionStatus
	if err := json.Unmarshal([]byte(`{"id":"child","status":"active","activeTurnId":"answer","completedTurnId":"summary","silentCompletion":true}`), &item); err != nil {
		return nil, err
	}
	rows := []protocol.SessionStatus{item}
	if f.duplicate.Load() {
		rows = append(rows, nativeStatus("child", false))
	}
	return rows, nil
}

func TestNativeStatusesAreScopedOrderedAndNeverReviveMissingSessions(t *testing.T) {
	f := &liveStatusFixture{}
	a := providerAdapter("agora-desktop", "", nil)
	a.Scope = func(context.Context) (string, error) { return "test-owner", nil }
	s := a.Sessions.(*providerSurface)
	s.snapshotProvider = f
	if _, err := s.Statuses(context.Background(), []string{"gone", "child"}); err == nil {
		t.Fatal("unbound observation")
	}
	_, base, c := extendedServer(t, []string{a.ID}, []Adapter{a})
	url := base + "/v1/adapters/" + a.ID + "/sessions/status?ids="
	for _, q := range []string{"", "child,child", "gone,%2F", "gone,,child"} {
		if code, _ := adapterRequest(t, c, "GET", url+q, nil, nil); code == 200 {
			t.Fatalf("accepted %q", q)
		}
	}
	code, b := adapterRequest(t, c, "GET", url+"gone,child", nil, nil)
	var reply statusesResponse
	if code != 200 || json.Unmarshal(b, &reply) != nil || len(reply.Statuses) != 2 || f.calls.Load() != 1 {
		t.Fatalf("%d, %s, calls=%d", code, b, f.calls.Load())
	}
	first, next := reply.Statuses[0], reply.Statuses[1]
	if first.ID != "gone" || first.Status != nil || next.ID != "child" || next.Status == nil || *next.Status != "active" {
		t.Fatalf("bad status: %s", b)
	}
	var wire struct {
		Statuses []struct {
			Silent *bool `json:"silentCompletion"`
		}
	}
	if err := json.Unmarshal(b, &wire); err != nil || wire.Statuses[0].Silent != nil || wire.Statuses[1].Silent == nil || !*wire.Statuses[1].Silent ||
		next.CompletedTurnID == nil || *next.CompletedTurnID != "summary" || next.ActiveTurnID == nil || *next.ActiveTurnID != "answer" {
		t.Fatalf("notification metadata must follow only the completed turn: %s", b)
	}
	f.duplicate.Store(true)
	if code, _ = adapterRequest(t, c, "GET", url+"gone,child", nil, nil); code == 200 || f.calls.Load() != 2 {
		t.Fatal("ambiguous owner observation")
	}
}
