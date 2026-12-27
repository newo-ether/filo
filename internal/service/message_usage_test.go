package service

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

func TestMessageInfoPreservesReportedValuesAndInvalidatesLazyPayloads(t *testing.T) {
	var page protocol.ConversationPage
	err := json.Unmarshal([]byte(`{"messages":[
        {"role":"assistant","id":"a","nativeId":"a","turnId":"run","text":"body","modelName":"Desktop label (Relay)"},
        {"role":"assistant","id":"a2","nativeId":"a","turnId":"run","text":"more","modelName":"Desktop label (Relay)",
         "tokenUsage":{"totalTokenCount":300,"inputTokenCount":200,"cachedInputTokenCount":0,"outputTokenCount":100,"generationDurationMs":2000,"extra":"private"}}
    ]}`), &page)
	if err != nil || len(page.Messages) != 2 {
		t.Fatal(err)
	}
	if bytes.Contains(Marshal(page.Messages[0]), []byte("tokenUsage")) {
		t.Fatal("invented usage")
	}
	msg := page.Messages[1]
	node := MessageNode(msg, nil)
	for _, raw := range [][]byte{Marshal(node), Marshal(msg)} {
		var record protocol.MessageIdentity
		if err := json.Unmarshal(raw, &record); err != nil {
			t.Fatal(err)
		}
		usage := record.TokenUsage
		if usage == nil || record.ModelName != "Desktop label (Relay)" ||
			usage.TotalTokenCount != 300 || usage.InputTokenCount == nil || *usage.InputTokenCount != 200 ||
			usage.CachedInputTokenCount == nil || *usage.CachedInputTokenCount != 0 ||
			usage.OutputTokenCount == nil || *usage.OutputTokenCount != 100 ||
			usage.GenerationDurationMs == nil || *usage.GenerationDurationMs != 2000 ||
			usage.ReasoningTokenCount != nil || bytes.Contains(raw, []byte("private")) {
			t.Fatal("message info mismatch")
		}
	}
	msg.TokenUsage = nil
	if MessageNode(msg, nil).Revision == node.Revision {
		t.Fatal("statistics did not invalidate the old payload")
	}
}
