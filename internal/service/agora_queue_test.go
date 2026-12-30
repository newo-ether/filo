package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

// Both the private worker and the encrypted gateway run with the real
// projection and binding logic. Only the desktop mailbox is synthetic.
type agoraQueueFixture struct {
	snapshotProvider
	rotated, removed         atomic.Bool
	reads, attempts, changes atomic.Int32
	detail                   atomic.Pointer[protocol.Text]
}

func (f *agoraQueueFixture) Scope(context.Context) (string, error) {
	if f.rotated.Load() {
		return "replacement-owner", nil
	}
	return "test-desktop", nil
}

func (f *agoraQueueFixture) Page(context.Context, string, string) (protocol.ConversationPage, error) {
	f.reads.Add(1)
	rows := []protocol.QueuedInput{
		{ID: "manual-first", Text: "same", Removable: true},
		{ID: "manual-next", Text: "same", AttachmentCount: 2, Removable: true},
		{ID: "old", Text: "same"},
	}
	if f.removed.Load() {
		rows = append(rows[:1], rows[2:]...)
	}
	page := protocol.ConversationPage{Queued: rows}
	for _, state := range []string{"running", "completed", "failed", "stopped", ""} {
		page.Messages = append(page.Messages, protocol.Message{
			MessageIdentity: protocol.MessageIdentity{ID: "m-" + state, Role: "assistant", Compaction: state, TurnID: "t"},
			CompactDetail:   f.detail.Load(),
		})
	}
	return page, nil
}

func (f *agoraQueueFixture) RemoveQueued(ctx context.Context, id, queueID string) error {
	f.attempts.Add(1)
	if protocol.NativeScopeID(ctx) != "test-desktop" || protocol.AccessBinding(ctx) != providerIdentity("test-desktop", id) ||
		id != "chat" || queueID != "manual-next" || !f.removed.CompareAndSwap(false, true) {
		return sourceAccessChanged()
	}
	return nil
}

type agoraQueueTest struct {
	*agoraQueueFixture
	client *http.Client
	path   string
}

func openAgoraQueue(t *testing.T, source string, writable bool) *agoraQueueTest {
	t.Helper()
	f := &agoraQueueFixture{}
	a := providerAdapterFor(source, f, func(actual, id string) {
		if actual != source || id != "chat" {
			t.Error("wrong session notification")
		}
		f.changes.Add(1)
	})
	if !writable {
		a.Capabilities = readOnlyCaps(a.Capabilities)
	}
	_, base, client := extendedServer(t, []string{source}, []Adapter{a})
	return &agoraQueueTest{f, client, base + "/v1/adapters/" + source + "/sessions/chat"}
}

func (q *agoraQueueTest) topology(t *testing.T) protocol.TopologyPage {
	t.Helper()
	code, raw := adapterRequest(t, q.client, "GET", q.path+"/topology", nil, nil)
	var page protocol.TopologyPage
	if code != 200 || json.Unmarshal(raw, &page) != nil || page.Access == nil ||
		bytes.Contains(raw, []byte(`"compactDetail"`)) || len(page.Nodes) != 5 {
		t.Fatalf("unexpected topology %d (%d bytes)", code, len(raw))
	}
	return page
}

func TestAgoraQueueRemovalIsBoundToOneWaitingManualInput(t *testing.T) {
	q := openAgoraQueue(t, "agora-desktop", true)
	page := q.topology(t)
	if len(page.Queued) != 3 || !page.Queued[1].Removable || page.Queued[2].Removable ||
		page.Queued[1].AttachmentCount != 2 || page.Runtime != nil {
		t.Fatal("the native waiting queue lost its row capabilities")
	}
	binding := page.Access.Binding
	send := func(id string) (int, []byte) {
		return adapterRequest(t, q.client, "POST", q.path+"/queue-remove", map[string]any{"accessBinding": binding, "queueId": id}, nil)
	}
	reads := q.reads.Load()
	code, raw := send("manual-next")
	if code != 200 || string(bytes.TrimSpace(raw)) != `{"accepted":true}` ||
		q.attempts.Load() != 1 || q.changes.Load() != 1 || q.reads.Load() != reads {
		t.Fatalf("unexpected queue acknowledgement %d %s, reads %d, attempts %d, notifications %d",
			code, raw, q.reads.Load(), q.attempts.Load(), q.changes.Load())
	}
	if retry, _ := send("manual-next"); retry < 400 || q.attempts.Load() != 2 || q.changes.Load() != 1 {
		t.Fatal("the missing row was accepted, replayed or notified again")
	}
	rows := q.topology(t).Queued
	if len(rows) != 2 || rows[0].ID != "manual-first" || rows[1].ID != "old" {
		t.Fatal("a different same-content input disappeared")
	}
}

func TestAgoraQueueRemovalRefusesAmbiguousRequestsAndChangedBindings(t *testing.T) {
	q := openAgoraQueue(t, "agora-desktop", true)
	binding := q.topology(t).Access.Binding
	raw := fmt.Sprintf(`{"accessBinding":%q,"queueId":"manual-next"}`, binding)
	url := q.path + "/queue-remove"
	for _, bad := range []string{
		`{}`, `{"queueId":"manual-next"}`, `[]`, raw + raw,
		fmt.Sprintf(`{"accessBinding":%q}`, binding),
		raw[:len(raw)-1] + `,"queueId":"manual-first"}`,
		raw[:len(raw)-1] + `,"accessBinding":"x"}`,
		raw[:len(raw)-1] + `,"attachments":[]}`,
		raw[:len(raw)-1] + `,"attachments":null}`,
		raw[:len(raw)-1] + `,"index":1}`,
		strings.Replace(raw, `"manual-next"`, "1", 1),
		strings.Replace(raw, `"manual-next"`, "null", 1),
		strings.Replace(raw, "manual-next", "", 1),
		strings.Replace(raw, "manual-next", "manual/next", 1),
		strings.Replace(raw, "manual-next", strings.Repeat("a", 257), 1),
		strings.Replace(raw, binding, "wrong", 1),
	} {
		if code, _ := adapterRequest(t, q.client, "POST", url, []byte(bad), nil); code < 400 {
			t.Fatal("ambiguous queue identity accepted")
		}
	}
	if code, _ := adapterRequest(t, q.client, "POST", q.path+"2/queue-remove", []byte(raw), nil); code < 400 {
		t.Fatal("a binding transferred to another conversation")
	}
	q.rotated.Store(true)
	if code, _ := adapterRequest(t, q.client, "POST", url, []byte(raw), nil); code < 400 || q.attempts.Load() != 0 || q.changes.Load() != 0 {
		t.Fatal("unbound dispatch reached the owner")
	}
}

func TestAgoraQueueAndCompactFieldsRespectSourceAndGrant(t *testing.T) {
	for _, source := range []string{"agora-desktop", "opencode-desktop"} {
		t.Run(source, func(t *testing.T) {
			q := openAgoraQueue(t, source, source != "agora-desktop")
			detail := protocol.Text("summary")
			q.detail.Store(&detail)
			page := q.topology(t)
			if len(page.Queued) != 3 || page.Queued[0].Removable || page.Nodes[0].HasCompactDetail != (source == "agora-desktop") {
				t.Fatal("feature escaped its native source or permission")
			}
			code, body := adapterRequest(t, q.client, "POST", q.path+"/queue-remove",
				map[string]any{"accessBinding": page.Access.Binding, "queueId": "manual-next"}, nil)
			if code < 400 || q.attempts.Load() != 0 || q.changes.Load() != 0 {
				t.Fatalf("unavailable operation returned %d %s", code, body)
			}
			if source != "agora-desktop" {
				code, body = adapterRequest(t, q.client, "GET", q.path, nil, nil)
				if code != 200 || bytes.Contains(body, []byte("summary")) || bytes.Contains(body, []byte("removable")) {
					t.Fatalf("foreign extension leaked, status %d", code)
				}
			}
		})
	}
}

func TestAgoraCompactDetailRevisionAndLazyBody(t *testing.T) {
	q := openAgoraQueue(t, "agora-desktop", true)
	old := q.topology(t)
	if old.Nodes[0].HasCompactDetail || !old.Nodes[0].HasContent {
		t.Fatal("older compact marker gained a body")
	}
	detail := protocol.Text("  visible\n" + strings.Repeat("x", partCharacters+1) + "\U0001f680  ")
	q.detail.Store(&detail)
	projected := q.topology(t)
	for index, node := range projected.Nodes {
		compact := index < 4
		if node.TextLength != 0 || node.HasCompactDetail != compact || (node.Revision != old.Nodes[index].Revision) != compact {
			t.Fatalf("node %d has invalid text length, detail marker or revision", index)
		}
	}
	get := func(node protocol.MessageNode) protocol.Message {
		t.Helper()
		request := []PayloadRequest{{ID: node.ID, Revision: node.Revision}}
		code, raw := adapterRequest(t, q.client, "GET", q.path+"/payloads?messages="+url.QueryEscape(string(Marshal(request))), nil, nil)
		var body PayloadResponse
		if code != 200 || json.Unmarshal(raw, &body) != nil || len(body.Messages) != 1 || body.Messages[0].Text != "" {
			t.Fatalf("unexpected lazy payload %d", code)
		}
		return body.Messages[0]
	}
	for _, node := range projected.Nodes[:4] {
		if got := get(node).CompactDetail; got == nil || *got != detail {
			t.Fatal("visible detail did not round-trip")
		}
	}
	if get(projected.Nodes[4]).CompactDetail != nil {
		t.Fatal("ordinary assistant acquired compact detail")
	}
	updated := protocol.Text("later preview")
	q.detail.Store(&updated)
	latest := q.topology(t).Nodes[0]
	if latest.Revision == projected.Nodes[0].Revision || *get(latest).CompactDetail != updated {
		t.Fatal("the live preview did not invalidate its payload")
	}
	var ordinary protocol.Message
	if json.Unmarshal([]byte(`{"text":"","compactDetail":null}`), &ordinary) != nil || ordinary.CompactDetail != nil ||
		bytes.Contains(Marshal(ordinary), []byte("compactDetail")) {
		t.Fatal("empty details broke a legacy record")
	}
}
