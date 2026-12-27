package service

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

type actionFixture struct {
	snapshotProvider
	accepted atomic.Int32
}

func (*actionFixture) Scope(context.Context) (string, error) { return "test-desktop", nil }
func (*actionFixture) Page(_ context.Context, id, _ string) (protocol.ConversationPage, error) {
	m := protocol.Message{MessageIdentity: protocol.MessageIdentity{ID: "m", TurnID: "t", Role: "assistant",
		Actions: &protocol.MessageActions{MessageID: "m", Revision: "2", BranchIndex: 0, BranchCount: 2, Fork: true, ForkConversation: true}}, Text: "reply"}
	return protocol.ConversationPage{Messages: []protocol.Message{m},
		Queued: []protocol.QueuedInput{{ID: "pending", Text: "file", AttachmentCount: 2}}}, nil
}
func (f *actionFixture) MessageAction(ctx context.Context, id string, a messageAction) (actionReceipt, error) {
	if protocol.NativeScopeID(ctx) != "test-desktop" || protocol.AccessBinding(ctx) == "" ||
		id != "chat" || a.MessageID != "m" || a.Revision != "2" || a.Text != "" {
		return actionReceipt{}, sourceAccessChanged()
	}
	if a.Action == "next" {
		return actionReceipt{Accepted: true, TargetMessageID: "sibling"}, nil
	}
	if a.Action == "previous" {
		return actionReceipt{Accepted: true, TargetMessageID: "m"}, nil
	}
	if a.Action != "fork" && a.Action != "forkConversation" {
		return actionReceipt{}, sourceAccessChanged()
	}
	f.accepted.Add(1)
	return actionReceipt{Accepted: true, SessionID: "new-chat"}, nil
}
func TestMessageActionsRequireAnExactSessionGrantAndRevision(t *testing.T) {
	for _, allow := range []bool{false, true} {
		f := &actionFixture{}
		a := providerAdapterFor("agora-desktop", f, nil)
		a.Capabilities.Controls.MessageActions = allow
		_, base, c := extendedServer(t, []string{a.ID}, []Adapter{a})
		path := base + "/v1/adapters/" + a.ID + "/sessions/chat"
		status, raw := adapterRequest(t, c, "GET", path+"/topology", nil, nil)
		var page protocol.TopologyPage
		if status != 200 || json.Unmarshal(raw, &page) != nil || len(page.Nodes) != 1 || page.Nodes[0].Actions == nil ||
			!page.Nodes[0].Actions.Fork || !page.Nodes[0].Actions.ForkConversation || page.Nodes[0].Actions.BranchCount != 2 ||
			len(page.Queued) != 1 || page.Queued[0].AttachmentCount != 2 ||
			page.Access == nil || page.Access.Capabilities.Controls.MessageActions != allow {
			t.Fatalf("topology %d %s", status, raw)
		}
		send := func(p, binding, rev, extra string) int {
			input := map[string]any{"accessBinding": binding, "action": "fork", "messageId": "m", "revision": rev}
			if extra != "" {
				input["text"] = extra
			}
			code, b := adapterRequest(t, c, "POST", p+"/message-action", input, nil)
			if code == 200 {
				var r actionReceipt
				if json.Unmarshal(b, &r) != nil || !r.Accepted || r.SessionID != "new-chat" {
					t.Fatalf("fork returned %s", b)
				}
			}
			return code
		}
		binding := page.Access.Binding
		if send(path+"2", binding, "2", "") == 200 || send(path, binding, "1", "") == 200 ||
			send(path, binding, "2", "extra") == 200 || send(path, "", "2", "") == 200 || f.accepted.Load() != 0 {
			t.Fatal("an unbound or stale action was executed")
		}
		for _, action := range []string{"next", "previous"} {
			code, data := adapterRequest(t, c, "POST", path+"/message-action", map[string]any{
				"accessBinding": binding, "action": action, "messageId": "m", "revision": "2",
			}, nil)
			var receipt actionReceipt
			if allow && action == "next" {
				if code != 200 || json.Unmarshal(data, &receipt) != nil || receipt.TargetMessageID != "sibling" {
					t.Fatalf("missing selected sibling %d %s", code, data)
				}
			} else if code == 200 {
				t.Fatalf("invalid sibling receipt %s", data)
			}
		}
		forkPath, data := adapterRequest(t, c, "POST", path+"/message-action", map[string]any{
			"accessBinding": binding, "action": "forkConversation", "messageId": "m", "revision": "2",
		}, nil)
		var result actionReceipt
		if (forkPath == 200) != allow || allow && (json.Unmarshal(data, &result) != nil || result.SessionID != "new-chat") {
			t.Fatalf("conversation fork grant=%v code=%d %s", allow, forkPath, data)
		}
		code := send(path, binding, "2", "")
		if allow && (code != 200 || f.accepted.Load() != 2) || !allow && (code != 501 || f.accepted.Load() != 0) {
			t.Fatalf("grant=%v code=%d calls=%d", allow, code, f.accepted.Load())
		}
	}
}
