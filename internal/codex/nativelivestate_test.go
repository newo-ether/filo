package codex

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/newo-ether/filo/internal/nativejson"
)

func TestNativeLiveStateRefreshesNewTurnAndKeepsConcurrentNotification(t *testing.T) {
	fixture := newRpcFixture(t)
	state := &NativeLiveState{Rpc: fixture.rpc, ID: "thread"}
	state.Receive("turn/completed", map[string]any{"threadId": "thread", "turn": map[string]any{"id": "old", "status": "completed"}})
	read := func(turn map[string]any, during func()) map[string]any {
		t.Helper()
		done := make(chan requestResult, 1)
		go func() { value, err := state.State("thread"); done <- requestResult{value, err} }()
		packet := fixture.nextLine(t)
		if packet["method"] != "thread/read" {
			t.Fatalf("unexpected request: %v", packet)
		}
		reply, _ := json.Marshal(map[string]any{"id": packet["id"], "result": map[string]any{"thread": map[string]any{"id": "thread", "status": map[string]any{"type": "idle"}}}})
		fixture.feedLine(t, string(reply))
		packet = fixture.nextLine(t)
		if packet["method"] != "thread/turns/list" {
			t.Fatalf("unexpected request: %v", packet)
		}
		if during != nil {
			during()
		}
		reply, _ = json.Marshal(map[string]any{"id": packet["id"], "result": map[string]any{"data": []any{turn}}})
		fixture.feedLine(t, string(reply))
		result := awaitResult(t, done)
		if result.err != nil {
			t.Fatal(result.err)
		}
		fields, _ := nativejson.Fields(result.value)
		return fields
	}
	value := read(map[string]any{"id": "new", "status": "inProgress"}, nil)
	turn, _ := nativejson.Fields(value["turn"])
	thread, _ := nativejson.Fields(value["thread"])
	status, _ := nativejson.Fields(thread["status"])
	if nativejson.Text(turn["id"]) != "new" || nativejson.Text(status["type"]) != "active" {
		t.Fatal("latest native turn did not replace old cached turn")
	}
	value = read(map[string]any{"id": "new", "status": "completed"}, func() {
		state.Receive("turn/started", map[string]any{"threadId": "thread", "turn": map[string]any{"id": "newer", "status": "inProgress"}})
		state.Receive("item/completed", map[string]any{"threadId": "thread", "turnId": "newer", "item": map[string]any{"type": "userMessage"}})
	})
	turn, _ = nativejson.Fields(value["turn"])
	if nativejson.Text(turn["id"]) != "newer" || value["hasUser"] != true {
		t.Fatal("in-flight read overwrote newer native evidence")
	}
	value = read(map[string]any{"id": "newer", "status": "inProgress"}, nil)
	if value["hasUser"] != true {
		t.Fatal("summary without items erased confirmed user message")
	}
}

func TestNativeLiveStateRejectsDifferentThread(t *testing.T) {
	if _, err := (&NativeLiveState{ID: "expected"}).State("other"); err == nil {
		t.Fatal("accepted another thread")
	}
}

// A loaded thread without its first turn can still accept input. A generic
// unsupported turn index is not empty-history evidence: it requires exact
// active-turn evidence before live state can replace the failed read.
func TestNativeLiveStateDistinguishesMissingAndUnsupportedTurnIndex(t *testing.T) {
	for _, test := range []struct {
		name    string
		message string
		code    float64
		active  bool
		wantErr bool
	}{
		{name: "unmaterialized", message: fmt.Sprintf(nativeUnmaterializedTurns, "thread"), code: -32600},
		{name: "generic unsupported without live turn", message: nativeTurnIndexUnavailable, code: -32601, wantErr: true},
		{name: "generic unsupported with live turn", message: nativeTurnIndexUnavailable, code: -32601, active: true},
		{name: "paginated unsupported without live turn", message: nativePaginatedUnavailable, code: -32601, wantErr: true},
		{name: "paginated unsupported with accepted turn", message: nativePaginatedUnavailable, code: -32601, active: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newRpcFixture(t)
			state := &NativeLiveState{Rpc: fixture.rpc, ID: "thread"}
			if test.active {
				state.AcceptTurnResponse(map[string]any{"turn": map[string]any{"id": "live", "status": "inProgress"}})
			}
			done := make(chan requestResult, 1)
			go func() { value, err := state.State("thread"); done <- requestResult{value, err} }()
			packet := fixture.nextLine(t)
			if packet["method"] != "thread/read" {
				t.Fatalf("unexpected request: %v", packet)
			}
			reply, _ := json.Marshal(map[string]any{"id": packet["id"], "result": map[string]any{
				"thread": map[string]any{"id": "thread", "status": map[string]any{"type": "idle"}}}})
			fixture.feedLine(t, string(reply))
			packet = fixture.nextLine(t)
			if packet["method"] != "thread/turns/list" {
				t.Fatalf("unexpected request: %v", packet)
			}
			reply, _ = json.Marshal(map[string]any{"id": packet["id"], "error": map[string]any{
				"code": test.code, "message": test.message}})
			fixture.feedLine(t, string(reply))
			result := awaitResult(t, done)
			if test.wantErr {
				if result.err == nil {
					t.Fatal("generic method failure hid the native turn history")
				}
				return
			}
			if result.err != nil {
				t.Fatal(result.err)
			}
			fields, _ := nativejson.Fields(result.value)
			if fields["materialized"] != false || fields["hasUser"] != false {
				t.Fatalf("unmaterialized task reported a materialized state: %v", fields)
			}
			if _, present := fields["turn"]; present != test.active {
				t.Fatalf("unexpected live turn projection: active=%v turn=%v", test.active, fields["turn"])
			}
		})
	}
}

func TestNativeLiveStateAcceptedTurnResponseKeepsNewerTerminalEvidence(t *testing.T) {
	state := &NativeLiveState{ID: "thread"}
	state.Receive("turn/started", map[string]any{"threadId": "thread",
		"turn": map[string]any{"id": "newer", "status": "inProgress"}})
	state.AcceptTurnResponse(map[string]any{"turn": map[string]any{"id": "older", "status": "inProgress"}})
	if nativejson.Text(state.turn["id"]) != "newer" {
		t.Fatal("late accepted response replaced a newer native turn")
	}
	state.Receive("turn/completed", map[string]any{"threadId": "thread",
		"turn": map[string]any{"id": "newer", "status": "interrupted"}})
	state.AcceptTurnResponse(map[string]any{"turn": map[string]any{"id": "newer", "status": "inProgress"}})
	if nativejson.Text(state.turn["status"]) != "interrupted" {
		t.Fatal("late accepted response reopened a terminal native turn")
	}
}

// An idle thread without any turn must not project a turn at all: an empty turn
// object is refused by every task-state reader.
func TestNativeLiveStateOmitsAbsentTurn(t *testing.T) {
	fixture := newRpcFixture(t)
	state := &NativeLiveState{Rpc: fixture.rpc, ID: "thread"}
	done := make(chan requestResult, 1)
	go func() { value, err := state.State("thread"); done <- requestResult{value, err} }()
	packet := fixture.nextLine(t)
	if packet["method"] != "thread/read" {
		t.Fatalf("unexpected request: %v", packet)
	}
	reply, _ := json.Marshal(map[string]any{"id": packet["id"], "result": map[string]any{
		"thread": map[string]any{"id": "thread", "status": map[string]any{"type": "idle"}}}})
	fixture.feedLine(t, string(reply))
	packet = fixture.nextLine(t)
	if packet["method"] != "thread/turns/list" {
		t.Fatalf("unexpected request: %v", packet)
	}
	reply, _ = json.Marshal(map[string]any{"id": packet["id"], "result": map[string]any{"data": []any{}}})
	fixture.feedLine(t, string(reply))
	result := awaitResult(t, done)
	if result.err != nil {
		t.Fatal(result.err)
	}
	fields, _ := nativejson.Fields(result.value)
	if _, present := fields["turn"]; present {
		t.Fatalf("idle task reported a turn: %v", fields["turn"])
	}
	if fields["materialized"] != true {
		t.Fatalf("task lost its materialized flag: %v", fields)
	}
}
