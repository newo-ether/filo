package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

func TestOpenCodeIdleOnlyReportsUnseenFailures(t *testing.T) {
	// OpenCode returns the newest record first. The final idle event can
	// echo a failure already attached to the preceding assistant response.
	var rows []openCodeMessage
	if err := json.Unmarshal([]byte(`[
  {"id":"end-3","type":"idle","outcome":"failed","error":{"message":"cancelled"}},
  {"id":"user-3","type":"user","text":"cancel"},
  {"id":"end-2","type":"idle","outcome":"failed","error":{"message":"cleanup failed"}},
  {"id":"reply-2","type":"assistant","error":{"message":"provider failed"}},
  {"id":"user-2","type":"user","text":"retry"},
  {"id":"end-1","type":"idle","outcome":"failed","error":{"message":"provider failed"}},
  {"id":"reply-1","type":"assistant","content":[{"type":"text","text":"partial"}],"error":{"message":"provider failed"}},
  {"id":"user-1","type":"user","text":"go"}
 ]`), &rows); err != nil {
		t.Fatal(err)
	}
	var page protocol.ConversationPage
	if err := projectOpenCode(&page, rows); err != nil {
		t.Fatal(err)
	}
	want := []struct {
		native, turn, text string
		failed             bool
	}{
		{"user-1", "user-1", "go", false},
		{"reply-1", "user-1", "partial", false},
		{"reply-1", "user-1", "provider failed", true},
		{"user-2", "user-2", "retry", false},
		{"reply-2", "user-2", "provider failed", true},
		{"end-2", "user-2", "cleanup failed", true},
		{"user-3", "user-3", "cancel", false},
		{"end-3", "user-3", "cancelled", true},
	}
	if len(page.Messages) != len(want) {
		t.Fatalf("got %d messages, want %d", len(page.Messages), len(want))
	}
	for i, w := range want {
		m := page.Messages[i]
		if m.NativeID != w.native || m.TurnID != w.turn || string(m.Text) != w.text || (m.Error.Known && m.Error.Value) != w.failed {
			t.Errorf("row %d: got %s in %s: %q error=%v, want %+v", i, m.NativeID, m.TurnID, m.Text, m.Error, w)
		}
	}
}

type openCodeSplitReader struct {
	sessionAPI
	older string
}

func (r openCodeSplitReader) request(_ context.Context, path string, _ any, out any) error {
	var raw string
	switch path {
	case "session/test/message?limit=50&order=desc":
		raw = `{"data":[{"type":"user","id":"new","text":"again"},{"type":"idle","id":"end","outcome":"failed","error":{"message":"failed"}}],"cursor":{"next":"before=end"}}`
	case "session/test/message?cursor=before%3Dend":
		raw = r.older
	default:
		return errors.New("unexpected history path")
	}
	return json.Unmarshal([]byte(raw), out)
}

func TestOpenCodeSplitIdleFailure(t *testing.T) {
	for _, test := range []struct {
		name, older string
		want        int
	}{
		{"echo", `{"data":[{"type":"assistant","id":"a","error":{"message":"failed"}}],"cursor":{}}`, 1},
		{"different", `{"data":[{"type":"assistant","id":"a","error":{"message":"other"}}],"cursor":{}}`, 2},
		{"unreadable", "", 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := &openCodeProvider{openCodeSplitReader{older: test.older}}
			page, err := p.Page(t.Context(), "test", "")
			if err != nil || len(page.Messages) != test.want || page.NextCursor == nil || *page.NextCursor != "before=end" {
				t.Fatalf("split failure, messages=%d cursor=%v err=%v", len(page.Messages), page.NextCursor, err)
			}
			if test.name == "echo" {
				older, err := p.Page(t.Context(), "test", *page.NextCursor)
				if err != nil || len(older.Messages) != 1 || older.Messages[0].NativeID != "a" || !older.Messages[0].Error.Value {
					t.Fatalf("missing original assistant error, err=%v", err)
				}
			}
		})
	}
}
