package codex

import (
	"bytes"
	"github.com/newo-ether/filo/internal/protocol"
	"io"
	"strings"
	"testing"
)

func TestCommandApprovalWithCancellationInsteadOfDecline(t *testing.T) {
	for choice, want := range map[string]string{"allow-once": "accept", "cancel-turn": "cancel"} {
		params := map[string]any{"threadId": "t", "turnId": "u", "itemId": "i", "command": "Write-Output fixture", "kind": "command",
			"availableDecisions": []any{"accept", map[string]any{"acceptWithExecpolicyAmendment": map[string]any{}}, "cancel"}}
		state := &NativeLiveState{ID: "t", turn: map[string]any{"id": "u", "status": "inProgress"}}
		if !state.ReceiveQuestion(map[string]any{"method": commandApproval, "params": params, "id": "rpc"}) {
			t.Fatal("missing prompt")
		}
		q := state.questions[0].prompt
		if !q.CancelTurn || readQuestion(q) == nil {
			t.Fatal("wrong approval")
		}
		reply := map[string]any{"threadId": "t", "turnId": "u", "requestId": q.ID, "answers": map[string][]string{"decision": {"deny"}}}
		if _, err := state.questions.take(reply, "t", "u"); err == nil {
			t.Fatal("implicit cancellation")
		}
		reply["answers"] = map[string][]string{"decision": {choice}}
		fn, err := state.questions.take(reply, "t", "u")
		if err != nil {
			t.Fatal(err)
		}
		r, w := io.Pipe()
		var out bytes.Buffer
		if err := fn(NewRpc(r, &out)); err != nil || !strings.Contains(out.String(), `"decision":"`+want+`"`) {
			t.Fatal(err, out.String())
		}
		w.Close()
		params["availableDecisions"] = []any{"acceptForSession", "cancel"}
		if nativePrompt(commandApproval, params) != nil {
			t.Fatal("persistent only")
		}
		params["availableDecisions"] = []any{"accept", "decline", "cancel"}
		if p := nativePrompt(commandApproval, params); p == nil || p.CancelTurn {
			t.Fatal("prefer decline")
		}
	}
}

func TestPendingPermissionSurvivesUnrelatedNativeSettingsOnly(t *testing.T) {
	s := NewNativeTaskSession(nil)
	s.attached["t"] = &taskAttachment{}
	emit := func(mode string) {
		fields := PermissionPreset(mode)
		fields["effort"] = "high"
		s.Receive("thread/settings/updated", map[string]any{"threadId": "t", "threadSettings": fields})
	}
	emit("ask")
	s.pendingPermissions["t"] = "guardian"
	emit("ask")
	if s.pendingPermissions["t"] != "guardian" {
		t.Fatal("unrelated effort cleared pending choice")
	}
	emit("full")
	if s.pendingPermissions["t"] != "" {
		t.Fatal("desktop change did not invalidate pending choice")
	}
}

func TestRemoteApprovalIsBoundAndSingleUse(t *testing.T) {
	for _, method := range []string{commandApproval, fileApproval} {
		reader, writer := io.Pipe()
		var output bytes.Buffer
		rpc := NewRpc(reader, &output)
		e := &TaskExecutor{rpc: rpc, id: "thread", turn: &executorTurn{id: "turn", status: "inProgress"}}
		fields := map[string]any{"threadId": "thread", "turnId": "turn", "itemId": "action", "command": "fixture", "reason": "fixture"}
		e.handleRequest(map[string]any{"id": "request", "method": method, "params": fields})
		if len(e.questions) != 1 || e.questions[0].prompt.Approval == "" {
			t.Fatal("missing approval")
		}
		reply := map[string]any{"threadId": "thread", "turnId": "turn", "requestId": e.questions[0].prompt.ID, "answers": map[string][]string{"decision": {"always"}}}
		if _, err := e.answerQuestion(reply); err == nil || output.Len() != 0 {
			t.Fatal("persistent grant")
		}
		reply["answers"] = map[string][]string{"decision": {"allow-once"}}
		reply["threadId"] = "another"
		if _, err := e.answerQuestion(reply); err == nil {
			t.Fatal("wrong owner")
		}
		reply["threadId"] = "thread"
		if _, err := e.answerQuestion(reply); err != nil || !strings.Contains(output.String(), `"decision":"accept"`) {
			t.Fatal(err, output.String())
		}
		if _, err := e.answerQuestion(reply); err == nil {
			t.Fatal("replay")
		}
		writer.Close()
		rpc.Close()
	}
}
func TestNativeOrderAndFinalPhase(t *testing.T) {
	activity, send := taskActivityFixture()
	tool := map[string]any{"id": "job", "type": "commandExecution", "command": "fixture", "status": "inProgress"}
	send("item/started", map[string]any{"item": tool})
	answer := taskActivityItem("answer", "done")
	answer["phase"] = "final_answer"
	send("item/completed", map[string]any{"item": answer})
	tool["status"] = "completed"
	send("item/completed", map[string]any{"item": tool})
	turn := "turn"
	persisted := []protocol.Message{taskActivityMessage("answer"), taskActivityMessage("job")}
	result := activity.Merge(persisted, &turn, true, false)
	if len(result) != 2 || result[0].ID != "job" || result[1].Phase != "final_answer" || persisted[0].ID != "answer" {
		t.Fatalf("%+v", result)
	}
}
func TestCompactionStaysInNativeOrderAfterCompletion(t *testing.T) {
	activity, send := taskActivityFixture()
	turn := "turn"
	item := map[string]any{"type": "contextCompaction", "id": "first"}
	send("item/started", map[string]any{"item": item})
	live := activity.Merge(nil, &turn, true, false)
	if len(live) != 1 || live[0].Compaction != "running" {
		t.Fatalf("start: %+v", live)
	}
	send("item/completed", map[string]any{"item": item})
	done := activity.Merge(nil, &turn, true, false)
	if len(done) != 1 || done[0].ID != live[0].ID || done[0].Compaction != "completed" ||
		len(activity.Merge(nil, &turn, false, false)) != 0 {
		t.Fatalf("completion: %+v", done)
	}
	second, err := RolloutItem(map[string]any{"type": "ContextCompaction", "id": "second", "text": "private"})
	if err != nil {
		t.Fatal(err)
	}
	turns := []NativeTurn{{ID: turn, Items: []map[string]any{
		item, taskActivityItem("report", "update"), second,
		{"type": "contextCompaction", "id": "third", "completed": false},
	}}}
	history := ProjectMessages(turns, true)
	if len(history) != 4 || history[0].ID != "first" || history[1].ID != "report" ||
		history[2].ID != "second" || history[2].Text != "" || history[2].Compaction != "completed" ||
		history[3].Compaction != "running" || len(ProjectMessages(turns, false)) != 1 ||
		len(activity.Merge(history, &turn, true, false)) != 4 {
		t.Fatalf("history: %+v", history)
	}
}

func TestPermissionRoundTripAndCompaction(t *testing.T) {
	for _, value := range []string{"ask", "guardian", "full"} {
		if readPermission(PermissionPreset(value)) != value {
			t.Fatal(value)
		}
	}
	if PermissionPreset("other") != nil {
		t.Fatal("invalid preset")
	}
	state := &NativeLiveState{ID: "thread", turn: map[string]any{"id": "turn", "status": "inProgress"}}
	params := map[string]any{"threadId": "thread", "turnId": "turn", "item": map[string]any{"type": "contextCompaction"}}
	state.Receive("item/started", params)
	if state.compactTurn != "turn" {
		t.Fatal("missing compaction")
	}
	state.Receive("item/completed", params)
	if state.compactTurn != "" {
		t.Fatal("stale compaction")
	}
}

func TestRemoteApprovalScopeAndDeferredPermission(t *testing.T) {
	fields := map[string]any{"threadId": "thread", "turnId": "turn", "itemId": "id", "grantRoot": "root"}
	if nativePrompt(fileApproval, fields) != nil {
		t.Fatal("session grant must stay on Desktop")
	}
	delete(fields, "grantRoot")
	edits := approvalEdits{}
	edits.observe("item/started", map[string]any{"turnId": "turn", "item": map[string]any{"type": "fileChange", "id": "id", "changes": []any{"fixture"}}}, "turn")
	if p := nativePrompt(fileApproval, fields, edits); p == nil || !strings.Contains(p.Questions[0].Question, "fixture") {
		t.Fatal("missing file changes")
	}
	err := decodeRpcError(map[string]any{"data": map[string]any{"errorType": "thread_settings_require_turn_start"}})
	if !err.RequiresTurnStart || decodeRpcError(map[string]any{"message": "thread_settings_require_turn_start"}).RequiresTurnStart {
		t.Fatal("defer only on structured native refusal")
	}
}

func TestStartAfterDormantTurnCannotLoseOrReopenNativeEvidence(t *testing.T) {
	previous := map[string]any{"id": "previous", "status": "completed"}
	state := &NativeLiveState{ID: "thread", turn: previous}
	response := state.NewTurnObserver()
	response(map[string]any{"turn": map[string]any{"id": "next", "status": "inProgress"}})
	if state.turn["id"] != "next" || state.predecessor != "previous" {
		t.Fatal("new start was lost")
	}
	state.Receive("turn/completed", map[string]any{"threadId": "thread", "turn": map[string]any{"id": "next", "status": "completed"}})
	late := state.NewTurnObserver()
	state.Receive("turn/started", map[string]any{"threadId": "thread", "turn": map[string]any{"id": "newer", "status": "inProgress"}})
	late(map[string]any{"turn": map[string]any{"id": "late", "status": "inProgress"}})
	if state.turn["id"] != "newer" || state.predecessor != "" {
		t.Fatal("late start displaced a native turn")
	}
}
