package service

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

func TestProjectedReceiptsKeepPendingAndPreferExactNativeAdmission(t *testing.T) {
	const a, b = "12345678-1234-1234-1234-123456789abc", "12345678-1234-1234-1234-123456789abd"
	page := protocol.ConversationPage{Queued: []protocol.QueuedInput{
		{ID: "local", ClientID: "not-a-mobile-request"},
		{ID: "second", ClientID: a},
		{ID: "third", ClientID: b},
	}}
	user := func(client, id string) protocol.Message {
		return protocol.Message{MessageIdentity: protocol.MessageIdentity{ID: id, Role: "user", ClientID: &client, TurnID: "run"}}
	}
	page.Messages = append(page.Messages, user(a, "admitted"))
	for i := range 160 {
		page.Messages = append(page.Messages, user(fmt.Sprintf("01234567-0000-0000-0000-%012d", i), "other"))
	}
	assistant := user(b, "wrong")
	assistant.Role = "assistant"
	page.Messages = append(page.Messages, assistant)
	projectInputReceipts(&page)
	if len(page.InputReceipts) != 128 {
		t.Fatal(len(page.InputReceipts))
	}
	seen := map[string]protocol.InputReceipt{}
	for _, r := range page.InputReceipts {
		if _, ok := seen[r.ClientID]; ok || r.Kind != "submitted_observed" {
			t.Fatal(r)
		}
		seen[r.ClientID] = r
	}
	if seen[a].State != "observed" || seen[a].MessageID != "admitted" || seen[b].State != "submitted" || seen[b].MessageID != "third" || seen[b].TurnID != "" {
		t.Fatal(seen[a], seen[b])
	}
}

func TestNativeReceiptRejectsMismatchedOrUnsupportedAcknowledgement(t *testing.T) {
	r := protocol.SendReceipt{ClientID: "one", MessageID: "queued-id", Kind: "submitted_observed", State: "submitted"}
	if !validInputReceipt(r, "one", true) || validInputReceipt(r, "two", true) || validInputReceipt(r, "one", false) {
		t.Fatal(r)
	}
	r.MessageID = ""
	r.State = "observed"
	if validInputReceipt(r, "one", true) {
		t.Fatal(r)
	}
	r.TurnID = "actual"
	if !validInputReceipt(r, "one", true) {
		t.Fatal(r)
	}
}

func TestProviderInputReconcilesOnlyEchoedClientIDs(t *testing.T) {
	const client = "01234567-0000-0000-0000-000000000001"
	var raw harnessPage
	if err := json.Unmarshal([]byte(`{"records":[{"type":"event","event":{"type":"user/message","time":123,"data":{
        "id":"native","turn":9,"role":"user","source":{"kind":"user","rpcId":"`+client+`"},
        "content":[{"type":"text","text":"same"},{"type":"private","text":"hidden"}]}}}]}`), &raw); err != nil {
		t.Fatal(err)
	}
	var h, o, g protocol.ConversationPage
	turn, err := projectHarness(&h, raw)
	if err != nil {
		t.Fatal(err)
	}
	queued := harnessMessage{ID: "queue", Content: []textPart{{Type: "text", Text: "same"}}}
	queued.Source.Kind, queued.Source.RPCID = "user", client
	harnessSession{Queue: []harnessMessage{queued}}.runtime(&h, turn, raw)

	msg := openCodeMessage{Type: "user", ID: "native", Text: "same", Metadata: codeMeta{FiloClientID: client}}
	if err := projectOpenCode(&o, []openCodeMessage{msg}); err != nil {
		t.Fatal(err)
	}
	var steps []gravityStep
	if err := json.Unmarshal([]byte(`[{"metadata":{"executionId":"run"},"userInput":{"userResponse":"same","clientMessageId":"`+client+`"}}]`), &steps); err != nil {
		t.Fatal(err)
	}
	projectGravity(&g, gravityRow{id: "session"}, 0, steps, gravityModelData{})

	for expected, page := range map[string]protocol.ConversationPage{"9": h, "native": o, "run": g} {
		projectInputReceipts(&page)
		if len(page.Messages) != 1 || len(page.InputReceipts) != 1 {
			t.Fatal(expected, page)
		}
		m, r := page.Messages[0], page.InputReceipts[0]
		if m.NativeID == "" || m.ID != m.NativeID || m.Role != "user" || m.Text != "same" || m.TurnID != expected ||
			r.State != "observed" || r.ClientID != client || r.MessageID != m.ID || r.TurnID != expected {
			t.Fatal(expected, m, r)
		}
	}
	if len(h.Queued) != 1 || h.Queued[0].ID != "queue" || h.Queued[0].ClientID != client ||
		h.Queued[0].Text != "same" || h.Messages[0].Timestamp != 123 {
		t.Fatal("lost queue identity or event timestamp", h)
	}
	var local protocol.ConversationPage
	msg.Metadata.FiloClientID = "native-local"
	if err := projectOpenCode(&local, []openCodeMessage{msg}); err != nil {
		t.Fatal(err)
	}
	queued.Source.RPCID = "native-local"
	harnessSession{Queue: []harnessMessage{queued}}.runtime(&local, "", raw)
	projectInputReceipts(&local)
	if len(local.InputReceipts) != 0 || local.Messages[0].ClientID != nil || local.Queued[0].ClientID != "" {
		t.Fatal("local owner IDs became Remote receipts")
	}
}
