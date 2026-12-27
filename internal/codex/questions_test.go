package codex

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"
)

func TestNativeQuestionReplyRequiresExactPendingRequest(t *testing.T) {
	reader, writer := io.Pipe()
	defer writer.Close()
	var output bytes.Buffer
	rpc := NewRpc(reader, &output)
	defer rpc.Close()
	e := &TaskExecutor{rpc: rpc, id: "thread", turn: &executorTurn{id: "turn", status: "inProgress"}}
	rpc.SetHandlers(e.handleRequest, nil)
	packet := `{"method":"item/tool/requestUserInput","id":47,"params":{"threadId":"thread","turnId":"turn","questions":[{"id":"q","question":"Which?","options":[{"label":"A"}]},{"id":"note","question":"Note"}]}}`
	if err := rpc.dispatch(packet); err != nil {
		t.Fatal(err)
	}
	state, err := e.request("filo/task/state", map[string]any{"threadId": "thread"})
	if err != nil {
		t.Fatal(err)
	}
	prompt := readQuestion(state.(map[string]any)["question"])
	if prompt == nil || len(prompt.Questions) != 2 || prompt.ID == "" {
		t.Fatal("missing pending card")
	}
	input := map[string]any{"threadId": "thread", "turnId": "turn", "requestId": prompt.ID, "answers": map[string][]string{"q": {"A"}, "note": {}}}
	for _, field := range []string{"threadId", "turnId", "requestId", "answers"} {
		saved := input[field]
		input[field] = "wrong"
		if _, err := e.request("filo/task/answer", input); err == nil {
			t.Fatal(field)
		}
		input[field] = saved
	}
	if output.Len() != 0 {
		t.Fatal("stale answer forwarded")
	}
	if _, err := e.request("filo/task/answer", input); err != nil {
		t.Fatal(err)
	}
	if _, err := e.request("filo/task/answer", input); err == nil {
		t.Fatal("replayed reply")
	}
	var packetOut struct {
		ID     int
		Result struct {
			Answers map[string]struct{ Answers []string }
		}
	}
	if err := json.Unmarshal(output.Bytes(), &packetOut); err != nil {
		t.Fatal(err)
	}
	a := packetOut.Result.Answers
	if packetOut.ID != 47 || len(a["q"].Answers) != 1 || a["q"].Answers[0] != "A" || a["note"].Answers == nil {
		t.Fatal("wrong native response")
	}
}

func TestNativeQuestionResolutionAndSecretExclusion(t *testing.T) {
	question := map[string]any{"id": "q", "question": "Which?", "isSecret": true}
	params := map[string]any{"threadId": "thread", "turnId": "turn", "questions": []any{question}}
	if readQuestion(params) != nil {
		t.Fatal("secret prompt exposed")
	}
	delete(question, "isSecret")
	e := &TaskExecutor{id: "thread", turn: &executorTurn{id: "turn", status: "inProgress"}}
	e.receiveQuestion("first", params)
	e.receiveQuestion("second", params)
	if !e.questions.settle("serverRequest/resolved", map[string]any{"requestId": "first"}) || len(e.questions) != 1 || e.questions[0].requestID != "second" {
		t.Fatal("incorrect resolution")
	}
	e.questions.settle("turn/completed", nil)
	if len(e.questions) != 0 {
		t.Fatal("stale prompt after completion")
	}
}

func TestNativeNoticeIdentitySurvivesReconnectWithoutReusingGrant(t *testing.T) {
	params := map[string]any{"itemId": "shell-1", "turnId": "turn", "command": "pwd"}
	first := nativePrompt(commandApproval, params)
	second := nativePrompt(commandApproval, params)
	var a, b questionInbox
	if first == nil || second == nil || !a.add("old", first) || !b.add("new", second) {
		t.Fatal("pending requests unavailable")
	}
	if first.NoticeRef == "" || first.NoticeRef != second.NoticeRef || first.ID == second.ID {
		t.Fatal("a replay must keep only its notice identity")
	}
	if bytes.Contains(executorEncode(first), []byte(first.NoticeRef)) {
		t.Fatal("private hint leaked into question")
	}
	params["itemId"] = "shell-2"
	if first.NoticeRef == nativePrompt(commandApproval, params).NoticeRef {
		t.Fatal("consecutive identical commands need separate notifications")
	}
	params["itemId"] = "shell-1"
	params["approvalId"] = "second-decision"
	if first.NoticeRef == nativePrompt(commandApproval, params).NoticeRef {
		t.Fatal("different approval on same item")
	}
}
