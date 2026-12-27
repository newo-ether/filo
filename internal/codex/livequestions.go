package codex

import (
	"github.com/newo-ether/filo/internal/nativejson"
	"time"
)

// A verified Desktop or CLI connection receives requests from its loaded owner.
// Unsupported grant scopes and secrets remain on Desktop.
func (s *NativeLiveState) ReceiveQuestion(packet map[string]any) bool {
	if !NativeInteraction(packet["method"]) {
		return false
	}
	params, _ := nativejson.Fields(packet["params"])
	if nativejson.Text(params["threadId"]) != s.ID {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	prompt := nativePrompt(packet["method"], params, s.edits)
	if prompt == nil {
		return false
	}
	if s.turn != nil && (nativejson.Text(s.turn["id"]) != prompt.TurnID || nativejson.Text(s.turn["status"]) != "inProgress") {
		return false
	}
	return s.questions.add(packet["id"], prompt)
}

func (s *NativeLiveState) WithQuestion(id string) (any, error) {
	value, err := s.State(id)
	if err != nil {
		return nil, err
	}
	state, _ := nativejson.Fields(value)
	// Only this already-loaded connection may read the initial objective.
	// Unsupported versions leave the rest of the snapshot usable.
	s.goalOnce.Do(func() {
		value, err := s.Rpc.RequestTimeout("thread/goal/get", map[string]any{"threadId": id}, 1500*time.Millisecond)
		if err == nil {
			fields, _ := nativejson.Fields(value)
			s.initialGoal = fields["goal"]
		}
	})
	state["initialGoal"] = s.initialGoal
	turn, _ := nativejson.Fields(state["turn"])
	s.mu.Lock()
	defer s.mu.Unlock()
	state["compacting"] = s.compactTurn != "" && s.compactTurn == nativejson.Text(turn["id"])
	if len(s.questions) > 0 && s.questions[0].prompt.TurnID == nativejson.Text(turn["id"]) &&
		nativejson.Text(turn["status"]) == "inProgress" {
		state["question"] = s.questions[0].prompt
		state["questionNotice"] = s.questions[0].prompt.NoticeRef
	}
	return state, nil
}

func (s *NativeLiveState) AnswerQuestion(params any) (any, error) {
	fields, _ := nativejson.Fields(params)
	s.mu.Lock()
	if nativejson.Text(s.turn["status"]) != "inProgress" {
		s.mu.Unlock()
		return nil, rejectExecutor("Native question is no longer active")
	}
	reply, err := s.questions.take(fields, s.ID, nativejson.Text(s.turn["id"]))
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if err = reply(s.Rpc); err != nil {
		return nil, err
	}
	return map[string]any{"answered": true}, nil
}
