package service

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

func TestGenerationOnlyNodesCarryTerminalOrRetryExactlyOnce(t *testing.T) {
	var m protocol.Message
	if err := json.Unmarshal([]byte(`{"id":"model","turnId":"turn","role":"assistant","text":"","generationStatus":null,"retry":null,"activity":null}`), &m); err != nil {
		t.Fatal(err)
	}
	original := MessageNode(m, nil)
	if original.HasContent || bytes.Contains(Marshal(m), []byte("generationStatus")) || bytes.Contains(Marshal(m), []byte("retry")) {
		t.Fatal("legacy body changed")
	}
	for _, extra := range []string{`{"generationStatus":"stopped"}`, `{"generationStatus":"failed","errorCode":"context_length_exceeded"}`, `{"retry":{"attempt":2,"maximum":5}}`} {
		row := m
		if err := json.Unmarshal([]byte(extra), &row); err != nil {
			t.Fatal(err)
		}
		node := MessageNode(row, nil)
		if !node.HasContent || node.Revision == original.Revision || node.GenerationStatus != row.GenerationStatus || node.Retry != row.Retry || node.ErrorCode != row.ErrorCode {
			t.Fatalf("bad node %s", Marshal(node))
		}
		row.Text = protocol.Text(strings.Repeat("A", partCharacters+2))
		parts := splitTextParts([]protocol.Message{row})
		if len(parts) != 2 || parts[0].GenerationStatus != "" || parts[0].Retry != nil || parts[1].GenerationStatus != row.GenerationStatus || parts[1].Retry != row.Retry {
			t.Fatal("duplicate or lost marker")
		}
	}
}

func TestNativeDetailPreservesResultAndStatusAcrossDeferral(t *testing.T) {
	var msg protocol.Message
	if err := json.Unmarshal([]byte(`{"id":"t","turnId":"u","role":"assistant","text":"","generationStatus":"stopped","activity":{"type":"tool","toolName":"shell_exec","state":"succeeded","arguments":"{}","target":"lab","displayName":"Shell","progressFraction":null,"result":"plain","resultText":null,"structuredResult":null}}`), &msg); err != nil {
		t.Fatal(err)
	}
	full := protocol.Text(`{"result":{"exit_code":0,"state":"succeeded","output":"` + strings.Repeat("x", 8192) + `"},"server":"lab"}`)
	msg.Activity.StructuredResult = &full
	msg.Activity.ResultText = &full
	n := MessageNode(msg, nil)
	if n.GenerationStatus != "stopped" || n.Activity.State != "succeeded" {
		t.Fatal("turn and tool status conflated")
	}
	page := protocol.ConversationPage{Messages: []protocol.Message{msg}, Nodes: []protocol.MessageNode{n}}
	previewToolBodies(&page, true)
	a := page.Messages[0].Activity
	if !a.Deferred || a.ResultText != nil || a.StructuredResult == nil || !strings.Contains(string(*a.StructuredResult), `"exit_code":0`) || strings.Contains(string(*a.StructuredResult), "output") || a.Target != "lab" || a.Result.Value != "plain" {
		t.Fatal("bad preview")
	}
	if msg.Activity.StructuredResult != &full || msg.Activity.ResultText == nil || msg.Activity.Deferred || MessageNode(msg, nil).Revision != n.Revision {
		t.Fatal("preview mutated cache")
	}
	if !bytes.Contains(Marshal(msg), []byte(strings.Repeat("x", 8192))) {
		t.Fatal("lazy detail lost")
	}
	msg.Activity.StructuredResult = nil
	if n.Revision == MessageNode(msg, nil).Revision {
		t.Fatal("revision ignored structured payload")
	}
}
