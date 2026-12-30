package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

func previewTool(t *testing.T, tool string, native bool, result, structured protocol.Text) *protocol.Activity {
	t.Helper()
	msg := protocol.Message{MessageIdentity: protocol.MessageIdentity{ID: "id"}, Activity: &protocol.Activity{
		Type: "tool", ToolName: tool, Result: protocol.Known(result), StructuredResult: &structured,
	}}
	node := MessageNode(msg, nil)
	page := protocol.ConversationPage{Messages: []protocol.Message{msg}, Nodes: []protocol.MessageNode{node}}
	previewToolBodies(&page, native)
	if msg.Activity.Deferred || MessageNode(msg, nil).Revision != node.Revision || page.Nodes[0].Revision != node.Revision {
		t.Fatal("preview altered the full activity or its revision")
	}
	return page.Messages[0].Activity
}

func TestNativeDeferredToolCountsOnlyOriginalArrays(t *testing.T) {
	full := protocol.Text(`{"returned":2,"total":500,"tools":[{"body":"` + strings.Repeat("x", 6000) + `"},null],
		"files":[],"matches":false,"unknown":[1],"title":"hidden","delivery":"hidden",
		"_previewArraySizes":{"tools":500},"_previewAnsweredCount":5}`)
	questions := protocol.Text(`{"result":{"delivery":"queued","questions":6,"answered":false,
		"answers":[{"answered":true},{"answered":"true"},{"Answered":true},null,{"answered":false},
		{"answered":true,"answer":"` + strings.Repeat("y", 6000) + `"}],"_previewAnsweredCount":6}}`)
	a := previewTool(t, "mcp_search", true, full, full)
	want := protocol.Text(`{"_previewArraySizes":{"files":0,"tools":2},"returned":2,"total":500}`)
	if !a.Deferred || a.Result.Value != want || a.StructuredResult == nil || *a.StructuredResult != want {
		t.Fatal("wrong count, unrelated field or lost scalar in native result")
	}
	a = previewTool(t, "ask_user", true, questions, questions)
	want = `{"result":{"_previewAnsweredCount":2,"_previewArraySizes":{"answers":6},"answered":false,"delivery":"queued","questions":6}}`
	if a.Result.Value != want || a.StructuredResult == nil || *a.StructuredResult != want {
		t.Fatal("answer counts must reflect only true boolean values")
	}
	other := previewTool(t, "mcp_search", false, full, full)
	if other.StructuredResult == nil || *other.StructuredResult != `{"total":500}` || !strings.HasSuffix(string(other.Result.Value), "…") {
		t.Fatal("non-native projection changed")
	}
}

func TestNativeToolSummaryRetainsBoundsAndEmptyArrays(t *testing.T) {
	for _, name := range []string{"results", "matches", "files", "messages", "conversations", "tasks", "jobs", "devices", "servers", "tools", "answers"} {
		raw := protocol.Text(`{"` + name + `":[],"title":"example","data":"` + strings.Repeat("x", 5000) + `"}`)
		a := previewTool(t, "conversation_read", true, raw, raw)
		if !strings.Contains(string(a.Result.Value), `"_previewArraySizes":{"`+name+`":0}`) || !strings.Contains(string(a.Result.Value), `"title":"example"`) {
			t.Fatalf("lost empty array or title for %s", name)
		}
	}
	small := protocol.Text(`{"results":["x"]}`)
	if a := previewTool(t, "web_search", true, small, small); a.Deferred || a.Result.Value != small || *a.StructuredResult != small {
		t.Fatal("small result changed")
	}
	large := protocol.Text(`{"title":"` + strings.Repeat("t", 6000) + `","status":"ok","messages":[` + strings.Repeat("0,", 20000) + `0]}`)
	a := previewTool(t, "conversation_read", true, large, small)
	if len(a.Result.Value) > 4096 || !json.Valid([]byte(a.Result.Value)) || a.Result.Value != `{"_previewArraySizes":{"messages":20001},"status":"ok"}` {
		t.Fatal("preview retained oversized fields or miscounted a large array")
	}
}

func TestNativeToolSummaryOverflowPreservesPriorStatus(t *testing.T) {
	fields := map[string]any{"exit_code": 7, "messages": []int{1, 2}}
	for _, name := range []string{"title", "server", "state", "job_id", "error", "message", "provider", "type", "path", "status", "outcome"} {
		fields[name] = strings.Repeat("z", 380)
	}
	data, err := json.Marshal(fields)
	if err != nil || len(data) <= 4096 {
		t.Fatal("expected an oversized result")
	}
	a := previewTool(t, "conversation_read", true, protocol.Text(data), protocol.Text(data))
	if !a.Deferred || len(a.Result.Value) > 4096 || !strings.Contains(string(a.Result.Value), `"exit_code":7`) ||
		strings.Contains(string(a.Result.Value), `"title"`) || a.StructuredResult == nil || a.Result.Value != *a.StructuredResult {
		t.Fatal("optional hints displaced the original status")
	}
}
