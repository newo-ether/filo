package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

type interactionFixture struct {
	*adapterFixture
	page     protocol.SessionPage
	statuses func([]string) ([]protocol.SessionStatus, error)
	list     func()
}

func (s *interactionFixture) List(context.Context, string) (protocol.SessionPage, error) {
	if s.list != nil {
		s.list()
	}
	return s.page, nil
}
func (s *interactionFixture) Statuses(_ context.Context, ids []string) ([]protocol.SessionStatus, error) {
	if s.statuses == nil {
		return nil, errors.New("unexpected batch")
	}
	return s.statuses(ids)
}
func (s *interactionFixture) adapter(id string) Adapter {
	a := fixtureAdapter(id, s.adapterFixture, nil)
	a.Sessions = s
	return a
}

func TestInteractionFeedScopedEncryptedAndReadOnly(t *testing.T) {
	newFixture := func() *interactionFixture {
		return &interactionFixture{adapterFixture: newAdapterFixture(), page: protocol.SessionPage{
			Sessions: []protocol.Session{
				{ID: "session", Title: "PRIVATE TITLE", Cwd: "PRIVATE PATH"},
				{ID: "readonly", Access: &protocol.SessionAccess{Binding: "PRIVATE GRANT"}},
			},
			Statuses: []protocol.SessionStatus{
				{ID: "session", RequestID: "PRIVATE REQUEST"},
				{ID: "injected", RequestID: "PRIVATE REQUEST"},
				{ID: "readonly", RequestID: "PRIVATE REQUEST"},
			},
		}}
	}
	first, other := newFixture(), newFixture()
	other.page.Statuses[0].Approval = true
	_, base, client := encryptedAdapterServer(t, []Adapter{first.adapter("codex-cli"), other.adapter("codex-desktop")}, nil)
	read := func() interactionSnapshot {
		t.Helper()
		status, data := adapterRequest(t, client, "GET", base+"/v1/interactions", nil, nil)
		var v interactionSnapshot
		if status != 200 || json.Unmarshal(data, &v) != nil || len(v.Sources) != 2 || strings.Contains(string(data), "PRIVATE") {
			t.Fatalf("interaction metadata %d %s", status, data)
		}
		return v
	}
	result := read()
	for _, v := range result.Sources {
		if v.Scope != "scope_a" || v.Partial || len(v.Pending) != 1 || v.Pending[0].Session != "session" || !opaquePattern.MatchString(v.Pending[0].Event) {
			t.Fatalf("invalid projection %+v", v)
		}
	}
	a, b := result.Sources[0].Pending[0], result.Sources[1].Pending[0]
	if a.Event == b.Event || a.Approval || !b.Approval || !reflect.DeepEqual(result, read()) {
		t.Fatalf("identity/approval %+v", result)
	}
	first.list = func() { first.rotate("scope_b", "binding_b") }
	changed := read()
	if !changed.Sources[0].Partial || len(changed.Sources[0].Pending) != 0 || !reflect.DeepEqual(changed.Sources[1], result.Sources[1]) {
		t.Fatalf("stale scope %+v", changed)
	}
	if first.accessCalls+first.dispatches+other.accessCalls+other.dispatches != 0 {
		t.Fatal("alert query looked up execution rights")
	}
	if status, _ := adapterRequest(t, client, "POST", base+"/v1/interactions", map[string]any{}, nil); status < 400 {
		t.Fatal("feed accepted a write")
	}
	for _, source := range []*interactionFixture{first, other} {
		source.page.Statuses = nil
	}
	cleared := read()
	if cleared.Sources[0].Partial || cleared.Sources[0].Pending == nil || len(cleared.Sources[0].Pending) > 0 {
		t.Fatalf("resolution %+v", cleared)
	}
}

func TestInteractionStatusBatchesAndAdmission(t *testing.T) {
	active := "active"
	page := protocol.SessionPage{Sessions: []protocol.Session{{ID: "historical"}}}
	for i := range 27 {
		id := fmt.Sprintf("session-%02d", i)
		page.Sessions = append(page.Sessions, protocol.Session{ID: id, Status: protocol.Known(&active)})
	}
	var count []int
	native := &interactionFixture{statuses: func(batch []string) ([]protocol.SessionStatus, error) {
		count = append(count, len(batch))
		return []protocol.SessionStatus{{ID: batch[len(batch)-1], RequestID: "pending"}}, nil
	}}
	result, err := catalogInteractions(context.Background(), page, native)
	if err != nil || !reflect.DeepEqual(count, []int{12, 12, 3}) || len(result) != 3 || result[2].ID != "session-26" {
		t.Fatalf("batches %v %+v %v", count, result, err)
	}
	native.statuses = func([]string) ([]protocol.SessionStatus, error) {
		return []protocol.SessionStatus{{ID: "wrong-session", RequestID: "pending"}}, nil
	}
	if _, err := catalogInteractions(context.Background(), page, native); err == nil {
		t.Fatal("accepted foreign request")
	}
}

func TestInteractionRosterPaginatesWithoutReconcilingOnCursorLoop(t *testing.T) {
	next := "older"
	last := (*string)(nil)
	requests := 0
	list := func(_ context.Context, cursor string) (protocol.SessionPage, error) {
		requests++
		switch cursor {
		case "":
			return protocol.SessionPage{NextCursor: &next}, nil
		case next:
			return protocol.SessionPage{NextCursor: last, Sessions: []protocol.Session{{ID: "idle-old"}},
				Statuses: []protocol.SessionStatus{{ID: "idle-old", RequestID: "question"}}}, nil
		default:
			t.Fatalf("unexpected cursor")
			return protocol.SessionPage{}, nil
		}
	}
	rows, err := pagedInteractions(context.Background(), list, nil)
	if requests != 2 || err != nil || len(rows) != 1 || rows[0].ID != "idle-old" {
		t.Fatalf("pages %v %v", rows, err)
	}
	last = &next
	rows, err = pagedInteractions(context.Background(), list, nil)
	if requests != 4 || !errors.Is(err, errIncompleteAlerts) || len(rows) != 1 {
		t.Fatalf("duplicate cursor %v %v", rows, err)
	}
}
