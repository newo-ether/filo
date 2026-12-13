package codex

import (
	"encoding/json"
	"fmt"
	"github.com/newo-ether/filo/internal/protocol"
	"strings"
	"testing"
	"time"
)

func asyncEvent() map[string]any {
	return map[string]any{"threadId": "thread", "turnId": "turn", "item": map[string]any{
		"type": "agentMessage", "delivery": "async", "id": "call_42", "questions": []any{
			map[string]any{"title": "Which?", "options": []string{"A", "B"}},
			map[string]any{"title": "Extra?"}}}}
}

func TestAsyncCardSteersOnlyItsExactActiveTurn(t *testing.T) {
	f := newRpcFixture(t)
	s := NativeLiveState{Rpc: f.rpc, ID: "thread", turn: map[string]any{"id": "turn", "status": "inProgress"}}
	event := asyncEvent()
	s.Receive("item/completed", event)
	s.Receive("item/completed", event)
	if len(s.questions) != 1 {
		t.Fatal("duplicate or missing prompt")
	}
	q := s.questions[0].prompt
	if len(q.Questions) != 2 || q.Questions[0].Options[1].Label != "B" {
		t.Fatal(q)
	}
	input := map[string]any{"threadId": "thread", "turnId": "turn", "requestId": q.ID, "answers": map[string][]string{"0": {"B"}, "1": {"free text"}}}
	for _, field := range []string{"threadId", "turnId", "requestId"} {
		saved := input[field]
		input[field] = "old"
		if _, err := s.AnswerQuestion(input); err == nil {
			t.Fatal(field)
		}
		input[field] = saved
	}
	done := make(chan error, 1)
	go func() { _, err := s.AnswerQuestion(input); done <- err }()
	select {
	case line := <-f.lines:
		var request struct {
			ID     any
			Method string
			Params struct {
				ThreadID, ExpectedTurnID string
				Input                    []struct{ Text string }
			}
		}
		if json.Unmarshal([]byte(line), &request) != nil || request.Method != "turn/steer" || request.Params.ExpectedTurnID != "turn" || request.Params.ThreadID != "thread" || len(request.Params.Input) != 1 {
			t.Fatal(line)
		}
		text := request.Params.Input[0].Text
		var answers []asyncAnswer
		if json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(text, replyStart), replyEnd)), &answers) != nil ||
			len(answers) != 2 || answers[0].ID != `["request_user_input_async","call_42",0]` || answers[0].Answer != "B" || answers[1].Answer != "free text" {
			t.Fatal(text)
		}
		f.feedLine(t, fmt.Sprintf(`{"id":%s,"result":{"turnId":"turn"}}`, executorEncode(request.ID)))
	case <-time.After(2 * time.Second):
		t.Fatal("no steer")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := s.AnswerQuestion(input); err == nil {
		t.Fatal("replayed")
	}
}
func TestAsyncCardRejectsUnstructuredOrStaleAndSettlesOnDesktop(t *testing.T) {
	var box questionInbox
	event := asyncEvent()
	if box.observeAsync(event, "later") {
		t.Fatal("wrong turn")
	}
	msg := event["item"].(map[string]any)
	msg["delivery"] = "sync"
	if box.observeAsync(event, "turn") {
		t.Fatal("not async")
	}
	msg["delivery"] = "async"
	if !box.observeAsync(event, "turn") {
		t.Fatal("missing prompt")
	}
	body := executorEncode([]asyncAnswer{{ID: questionItemID("call_42", 0), Answer: "A"}})
	event["item"] = map[string]any{"type": "userMessage", "content": []any{map[string]any{"text": replyStart + string(body) + replyEnd}}}
	if !box.observeAsync(event, "turn") || len(box) != 0 {
		t.Fatal("desktop answer did not settle")
	}
}
func TestProgressPreservesGoalAcrossTurnAndRejectsStalePlan(t *testing.T) {
	s := NewNativeTaskSession(nil)
	s.attached["thread"] = settledAttachment()
	s.Receive("turn/plan/updated", map[string]any{"threadId": "thread", "turnId": "turn", "plan": []any{map[string]any{"step": "verify", "status": "inProgress"}}})
	s.Receive("thread/goal/updated", map[string]any{"threadId": "thread", "goal": map[string]any{"threadId": "thread", "objective": "ship", "status": "paused"}})
	p := &s.attached["thread"].progress
	var runtime protocol.Runtime
	p.project(&runtime, "turn")
	if len(runtime.Plan) != 1 || runtime.Plan[0].Status != "in_progress" || runtime.Goal == nil || runtime.Goal.Objective != "ship" {
		t.Fatal(runtime)
	}
	s.Receive("turn/started", map[string]any{"threadId": "thread", "turn": map[string]any{"id": "next"}})
	s.Receive("turn/plan/updated", map[string]any{"threadId": "thread", "turnId": "turn", "plan": []any{map[string]any{"step": "late", "status": "completed"}}})
	if len(p.plan) != 0 || p.goal == nil {
		t.Fatal("stale plan or lost goal")
	}
	s.Receive("thread/goal/cleared", map[string]any{"threadId": "elsewhere"})
	if p.goal == nil {
		t.Fatal("cross-thread clear")
	}
	s.Receive("thread/goal/cleared", map[string]any{"threadId": "thread"})
	if p.goal != nil || !p.goalObserved {
		t.Fatal("stale goal")
	}
}
