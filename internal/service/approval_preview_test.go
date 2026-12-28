package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

type approvalReader struct {
	sessionAPI
	body    string
	replies int
}

func (r *approvalReader) request(_ context.Context, path string, in any, out any) error {
	var data string
	switch path {
	case "session/s":
		data = `{"data":{"id":"s","time":{"busy":1}}}`
	case "session/s/permission":
		data = `{"data":[{"id":"request","sessionID":"s","action":"edit","resources":["x"],"message":"Check file","source":{"type":"tool","id":"part","messageID":"m"}}]}`
	case "session/s/message?limit=50&order=desc":
		data = r.body
	case "session/s/permission/request/reply":
		r.replies++
		return nil
	default:
		return sourceUnsupported()
	}
	return json.Unmarshal([]byte(data), out)
}
func TestOpenCodePreviewRequiresTheExactLiveCallAndBindsTheAnswer(t *testing.T) {
	const input = `{"id":"part","type":"tool","name":"write","state":{"status":"running","input":{"path":"x","content":"  a\n","private":"unused"}}}`
	const body = `{"data":[{"id":"m","type":"assistant","content":[` + input + `]}],"cursor":{}}`
	ctx := t.Context()
	owner := &approvalReader{body: body}
	p := openCodeProvider{owner}
	s, err := p.session(ctx, "s")
	if err != nil {
		t.Fatal(err)
	}
	read := func() *codePending {
		r, e := p.pending(ctx, s, s.activeTurn(), nil)
		if e != nil || r == nil {
			t.Fatalf("pending %v %v", r, e)
		}
		return r
	}
	q := read().question
	if q.ApprovalTool == nil || q.ApprovalTool.Name != "file_write" || strings.Contains(string(q.ApprovalTool.Arguments), "private") || !strings.Contains(string(q.ApprovalTool.Arguments), "Check file") {
		t.Fatalf("preview %v", q.ApprovalTool)
	}
	answer := map[string]any{"requestId": q.ID, "turnId": q.TurnID, "answers": map[string][]string{"decision": {"allow-once"}}}
	for _, pair := range [][2]string{{`"part"`, `"p2"`}, {`"m"`, `"m2"`}, {`"x"`, `"y"`}, {"running", "completed"}, {input, input + "," + input}, {`"content"`, `"missing"`}} {
		owner.body = strings.Replace(body, pair[0], pair[1], 1)
		if read().question.ApprovalTool != nil {
			t.Errorf("unbound preview for %q", pair[0])
		}
	}
	owner.body = strings.Replace(body, "  a", "  b", 1)
	if p.Answer(ctx, "s", answer) == nil || owner.replies != 0 {
		t.Fatal("approved a replaced payload")
	}
	owner.body = body
	if err = p.Answer(ctx, "s", answer); err != nil || owner.replies != 1 {
		t.Fatalf("original answer %v %d", err, owner.replies)
	}
}
func TestOpenCodeEditDeleteAndCommandPreviews(t *testing.T) {
	p := codePermission{Action: "edit", Resources: []string{"a.txt"}}
	tool := p.previewCall("", "edit", []byte(`{"path":"a.txt","oldString":"a","newString":"","replaceAll":true}`))
	if tool == nil || tool.Name != "file_edit" || !strings.Contains(string(tool.Arguments), `"new_string":""`) || !strings.Contains(string(tool.Arguments), `"replace_all":true`) {
		t.Fatal("lost deletion or replace all")
	}
	if p.previewCall("", "edit", []byte(`{"path":"a.txt","oldString":"x"}`)) != nil || p.previewCall("", "write", []byte(`{"path":"a.txt","content":"`+strings.Repeat("x", 24000)+`"}`)) != nil {
		t.Fatal("partial approval")
	}
	p = codePermission{Action: "bash", Resources: []string{"pwd"}}
	if c := p.previewCall("", "bash", []byte(`{"command":"pwd"}`)); c == nil || c.Name != "shell_exec" {
		t.Fatal("command lost")
	}
}
func TestHarnessPreviewUsesOnlyUnfinishedCallIDInCurrentTurn(t *testing.T) {
	const call = `{"type":"event","event":{"type":"tool/call","data":{"turn":6,"callId":"one","name":"edit","arguments":"{\"file_path\":\"x\",\"old_string\":\"before\",\"new_string\":\"after\"}"}}}`
	const result = `{"type":"event","event":{"type":"tool/result","data":{"message":{"toolCallId":"one"}}}}`
	q := &harnessQuestion{ID: "ask", Approval: true, Detail: "edit\nwhy", ToolName: "edit", CallID: "one"}
	row := harnessSession{Running: true, Question: q}
	for _, tc := range []struct {
		events string
		ok     bool
	}{{call, true}, {call + "," + strings.Replace(call, "one", "two", 1), true}, {call + "," + call, false}, {call + "," + result, false}, {strings.Replace(call, `"one"`, `"two"`, 1), false}, {strings.Replace(call, "6", "9", 1), false}, {call + `,{"type":"event","event":{"type":"turn/end"}}`, false}} {
		var page harnessPage
		if err := json.Unmarshal([]byte(`{"records":[`+tc.events+`]}`), &page); err != nil {
			t.Fatal(err)
		}
		var view protocol.ConversationPage
		row.runtime(&view, "6", page)
		request := view.Runtime.Question
		kind := "commandExecution"
		if tc.ok {
			kind = "fileChange"
		}
		if request == nil || request.Approval != kind || len(request.Questions) != 1 ||
			request.Questions[0].Header != kind || request.Questions[0].Question != q.Detail {
			t.Fatalf("approval and header must agree for %q: %+v", kind, request)
		}
		got := request.ApprovalTool
		if (got != nil) != tc.ok || got != nil && (got.Name != "file_edit" || !strings.Contains(string(got.Arguments), "why")) {
			t.Errorf("invalid call projection %v", got)
		}
	}
}
func TestGravityPreviewRequiresTargetAndNativeOperation(t *testing.T) {
	var s gravityStep
	s.Metadata.ToolCall.Name = "write_to_file"
	s.Metadata.ToolCall.ArgumentsJSON = `{"TargetFile":"a","CodeContent":"text","Overwrite":true}`
	if v := s.approvalPreview("write", "a"); v == nil || v.Name != "file_write" || !strings.Contains(string(v.Arguments), "Overwrite") {
		t.Fatal("missing write")
	}
	if s.approvalPreview("read", "a") != nil || s.approvalPreview("write", "b") != nil {
		t.Fatal("wrong operation or file")
	}
	s.Metadata.ToolCall.Name = "replace_file_content"
	s.Metadata.ToolCall.ArgumentsJSON = `{"TargetFile":"a","TargetContent":"x","ReplacementContent":""}`
	if v := s.approvalPreview("edit_file", "a"); v == nil || v.Name != "file_edit" {
		t.Fatal("missing edit")
	}
}
func TestGravityGrantPinsOnlyOneLiveOwner(t *testing.T) {
	row := gravityRow{id: "a", host: gravityHost{identity: "one"}}
	first := row.sessionGrant("scope", "cli")
	sibling := gravityRow{id: "b", host: gravityHost{identity: "two"}}
	if first.Binding == sibling.sessionGrant("scope", "cli").Binding || first.Binding != row.sessionGrant("scope", "cli").Binding {
		t.Fatal("unstable terminal")
	}
	row.host.identity = "two"
	second := row.sessionGrant("scope", "cli")
	if second.Binding == first.Binding || second.CanonicalSessionRef != first.CanonicalSessionRef {
		t.Fatal("changed host retained authority or changed session identity")
	}
}
