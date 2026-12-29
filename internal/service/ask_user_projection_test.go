package service

import (
	"encoding/json"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

func TestAgoraAskUserMarkerSurvivesNodeProjection(t *testing.T) {
	var m protocol.Message
	if err := json.Unmarshal([]byte(`{"role":"user","text":"choice","askUserReply":true}`), &m); err != nil {
		t.Fatal(err)
	}
	node := MessageNode(m, nil)
	if !node.AskUserReply {
		t.Fatal("missing native Ask User marker")
	}
	m.AskUserReply = false
	ordinary := MessageNode(m, nil)
	if ordinary.Revision == node.Revision {
		t.Fatal("cached payload must distinguish a reply from an ordinary row")
	}
	var fields map[string]any
	if err := json.Unmarshal(Marshal(ordinary), &fields); err != nil {
		t.Fatal(err)
	}
	if _, exists := fields["askUserReply"]; exists {
		t.Fatal("ordinary user message wire format changed")
	}
}
