package service

import (
	"fmt"
	"github.com/newo-ether/filo/internal/protocol"
	"testing"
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
