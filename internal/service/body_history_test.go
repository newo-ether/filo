package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/codex"
	"github.com/newo-ether/filo/internal/protocol"
)

// Use the same 16 raw items per read as indexed/RPC Codex history, before projection.
type denseBodySource struct {
	*adapterFixture
	pages int
}

func (f *denseBodySource) Read(ctx context.Context, id, cursor string, activity bool, excluded []string) (protocol.ConversationPage, error) {
	n, _ := strconv.Atoi(cursor)
	var page protocol.ConversationPage
	var items []map[string]any
	if n < f.pages {
		for i := 0; i < 16; i++ {
			key := fmt.Sprintf("tool-%d-%d", n, i)
			items = append(items, map[string]any{"id": key, "type": "commandExecution", "command": "echo secret-tool", "aggregatedOutput": strings.Repeat("log", 128), "status": "completed"})
		}
		next := strconv.Itoa(n + 1)
		page.NextCursor = &next
	} else {
		items = []map[string]any{{"id": "reply", "type": "agentMessage", "text": "result", "phase": "final_answer"}}
	}
	page.Messages = codex.ProjectMessages([]codex.NativeTurn{{ID: "turn", Items: items}}, activity)
	page.Queued = []protocol.QueuedInput{}
	return page, nil
}

func TestBodyHistoryDenseEncrypted(t *testing.T) {
	f := &denseBodySource{newAdapterFixture(), 7}
	a := fixtureAdapter("codex-cli", f.adapterFixture, nil)
	a.Sessions = f
	_, base, c := encryptedAdapterServer(t, []Adapter{a}, nil)
	path := base + "/v1/adapters/codex-cli/sessions/" + payloadSession + "?"
	for _, mode := range []string{"includeActivity=true&includeMetadata=true&toolDetails=lazy", "bodyRoles=user,assistant&bodyLimit=8"} {
		var elapsed []time.Duration
		for sample := 0; sample < 8; sample++ {
			begin := time.Now()
			const repeats = 10
			var calls, size int
			for range repeats {
				calls, size = 0, 0
				bodies := 0
				cursor := ""
				for {
					status, data := adapterRequest(t, c, "GET", path+mode+cursor, nil, nil)
					calls++
					size += len(data)
					var page protocol.ConversationPage
					if status != 200 || json.Unmarshal(data, &page) != nil || calls > 8 {
						t.Fatalf("HTTP %d, call %d", status, calls)
					}
					for _, m := range page.Messages {
						if m.Activity == nil && m.Text == "result" {
							bodies++
						}
					}
					if strings.HasPrefix(mode, "body") {
						if strings.Contains(string(data), "secret-tool") || len(page.Nodes) > 0 || len(page.Messages) != 1 || page.Access == nil {
							t.Fatal("expected only the final body on first request")
						}
					} else if calls <= 7 && (bodies != 0 || len(page.Messages) != 16 || page.Messages[0].Activity == nil) {
						t.Fatal("fixture must preserve seven dense activity pages")
					}
					if page.NextCursor == nil {
						break
					}
					cursor = "&cursor=" + url.QueryEscape(*page.NextCursor)
				}
				if bodies != 1 {
					t.Fatal("lost reply")
				}
			}
			if sample > 0 {
				elapsed = append(elapsed, time.Since(begin)/repeats)
			}
			if sample == 7 {
				slices.Sort(elapsed)
				t.Logf("%s: calls=%d JSON bytes=%d median of 7 batches of 10 per read=%s", mode, calls, size, elapsed[3])
			}
		}
	}
}

type bodyFixture struct {
	*adapterFixture
	read func(string) protocol.ConversationPage
}

func (f *bodyFixture) Read(ctx context.Context, id, cursor string, activity bool, excluded []string) (protocol.ConversationPage, error) {
	return f.read(cursor), nil
}
func (f *bodyFixture) view(t *testing.T) *adapterView {
	t.Helper()
	a := fixtureAdapter("codex-cli", f.adapterFixture, nil)
	a.Sessions = f
	server, _, _ := encryptedAdapterServer(t, []Adapter{a}, nil)
	v, err := server.adapters[a.ID].view(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func bodyRow(id, role, text string) protocol.Message {
	return protocol.Message{MessageIdentity: protocol.MessageIdentity{ID: id, Role: role, TurnID: "one"}, Text: protocol.Text(text)}
}
func TestBodyFilterResumeAfterAppend(t *testing.T) {
	ctx := context.Background()
	row := bodyRow("a", "assistant", "answer")
	comment := bodyRow("c", "assistant", "progress")
	comment.Phase = "commentary"
	activity := bodyRow("t", "assistant", "private")
	activity.Activity = &protocol.Activity{Type: "thought"}
	failed := bodyRow("e", "assistant", "error")
	failed.Error = protocol.Known(true)
	user := bodyRow("u", "user", "prompt")
	rows := []protocol.Message{user, comment, activity, failed, row}
	f := &bodyFixture{newAdapterFixture(), func(string) protocol.ConversationPage { return protocol.ConversationPage{Messages: rows} }}
	v := f.view(t)
	p, err := v.readBodies(ctx, "thread", "user,assistant", 1, "")
	if err != nil || len(p.Messages) != 1 || p.Messages[0].ID != "a" || p.NextCursor == nil {
		t.Fatal(p, err)
	}
	tok := *p.NextCursor
	rows = append(rows, bodyRow("b", "assistant", "appended"))
	next, err := v.readBodies(ctx, "thread", "user,assistant", 8, tok)
	if err != nil || len(next.Messages) != 1 || next.Messages[0].ID != "u" || next.NextCursor != nil {
		t.Fatal(next, err)
	}
	if _, err = v.readBodies(ctx, "thread", "user", 8, tok); err == nil {
		t.Fatal("cross-role cursor")
	}
	if _, err = v.readBodies(ctx, "other", "user,assistant", 8, tok); err == nil {
		t.Fatal("cross-session cursor")
	}
	one, err := v.readBodies(ctx, "thread", "assistant", 8, "")
	if err != nil || len(one.Messages) != 2 || one.Messages[0].ID != "a" || one.Messages[1].ID != "b" {
		t.Fatal(one, err)
	}
	f.rotate("scope_a", "replacement")
	if _, err = v.readBodies(ctx, "thread", "user,assistant", 8, tok); err == nil {
		t.Fatal("stale grant")
	}
}
func TestBodyBudgetAndRevocation(t *testing.T) {
	ctx := context.Background()
	f := &bodyFixture{adapterFixture: newAdapterFixture()}
	v := f.view(t)
	f.read = func(cursor string) protocol.ConversationPage {
		n, _ := strconv.Atoi(cursor)
		if n < 16 {
			next := strconv.Itoa(n + 1)
			return protocol.ConversationPage{NextCursor: &next}
		}
		rows := []protocol.Message{}
		for i := 0; i < 4; i++ {
			rows = append(rows, bodyRow(strconv.Itoa(i), "user", strings.Repeat("😀", 4001)))
		}
		return protocol.ConversationPage{Messages: rows}
	}
	a, err := v.readBodies(ctx, "thread", "user", 8, "")
	if err != nil || !a.ScanLimited || a.NextCursor == nil || len(a.Messages) != 0 {
		t.Fatal(err)
	}
	b, err := v.readBodies(ctx, "thread", "user", 8, *a.NextCursor)
	if err != nil || b.NextCursor == nil || len(b.Messages) != 2 || Size(b.Messages) > 32768 || len([]rune(b.Messages[0].Text)) != 4000 || !b.Messages[0].TextContinues.Value {
		t.Fatal(err)
	}
	c, err := v.readBodies(ctx, "thread", "user", 8, *b.NextCursor)
	if err != nil || c.NextCursor != nil || len(c.Messages) != 2 || c.Messages[1].ID != "1" {
		t.Fatal(err)
	}
	f.read = func(cursor string) protocol.ConversationPage {
		next := "same"
		return protocol.ConversationPage{NextCursor: &next}
	}
	if _, err = v.readBodies(ctx, "thread", "user", 8, ""); err == nil {
		t.Fatal("stuck native cursor")
	}
	f.read = func(cursor string) protocol.ConversationPage {
		if cursor != "" {
			f.rotate("scope_b", "new")
		}
		next := "next"
		return protocol.ConversationPage{Messages: []protocol.Message{bodyRow("x", "user", "private")}, NextCursor: &next}
	}
	if page, err := v.readBodies(ctx, "thread", "user", 8, ""); err == nil || len(page.Messages) > 0 {
		t.Fatal("released partial results")
	}
}

func TestBodyTextRevisionAndFragmentReplay(t *testing.T) {
	ctx := context.Background()
	full := strings.Repeat("a😀 ", 9000)
	row := bodyRow("long", "user", full)
	row.Timestamp = 1700000000000
	f := &bodyFixture{newAdapterFixture(), func(string) protocol.ConversationPage {
		return protocol.ConversationPage{Messages: splitTextParts([]protocol.Message{row})}
	}}
	v := f.view(t)
	v.Family = "claude"
	cursor := ""
	result := ""
	first := ""
	for i := 0; i < 8; i++ {
		page, err := v.readBodies(ctx, "thread", "user", 1, cursor)
		if err != nil || len(page.Messages) != 1 || page.Messages[0].ID != "long" || page.Messages[0].Timestamp != row.Timestamp || page.NextCursor != nil {
			t.Fatal(i, err)
		}
		result += string(page.Messages[0].Text)
		cursor = page.TextCursors["long"]
		if i == 0 {
			first = cursor
		}
		if cursor == "" {
			break
		}
	}
	if result != full || first == "" {
		t.Fatal("missing text")
	}
	row.Text += "edit"
	if _, err := v.readBodies(ctx, "thread", "user", 1, first); err == nil {
		t.Fatal("replayed changed revision")
	}
	row.Text = protocol.Text(full)
	row.TurnID = "branch"
	if _, err := v.readBodies(ctx, "thread", "user", 1, first); err == nil {
		t.Fatal("replayed wrong turn")
	}
}

func TestBodyUserReceiptEvidence(t *testing.T) {
	f := &bodyFixture{adapterFixture: newAdapterFixture()}
	v := f.view(t)
	x := bodyRow("u", "user", "plain")
	client := "exact-client"
	x.ClientID = &client
	a := x
	a.ID = "a"
	a.Role = "assistant"
	f.read = func(string) protocol.ConversationPage {
		return protocol.ConversationPage{Messages: []protocol.Message{x, a}}
	}
	p, err := v.readBodies(context.Background(), "thread", "user,assistant", 8, "")
	if err != nil || len(p.Messages) != 2 || p.Messages[0].ClientID != x.ClientID || p.Messages[0].TurnID != "one" || p.Messages[1].ClientID != nil {
		t.Fatal(err)
	}
}

func TestBodySearchBeforeTruncation(t *testing.T) {
	ctx := context.Background()
	f := &bodyFixture{newAdapterFixture(), func(string) protocol.ConversationPage {
		return protocol.ConversationPage{Messages: []protocol.Message{bodyRow("a", "user", "test.*"), bodyRow("b", "assistant", "test.*"),
			bodyRow("c", "user", strings.Repeat("😀", 6000)+"tEst.*"+strings.Repeat("Z", 400))}}
	}}
	v := f.view(t)
	got, err := v.scanBodies(ctx, "thread", "user", 1, "", "TEST.*")
	if err != nil || len(got.Messages) != 1 || !got.BodySearch || got.NextCursor == nil || len(got.TextCursors) != 0 {
		t.Fatal(err)
	}
	row := got.Messages[0]
	if row.ID != "c" || len([]rune(row.Text)) != 240 || !strings.Contains(string(row.Text), "tEst.*") {
		t.Fatal("invalid excerpt")
	}
	if _, err = v.scanBodies(ctx, "thread", "user", 1, *got.NextCursor, "changed"); err == nil {
		t.Fatal("cross-query cursor")
	}
	more, err := v.scanBodies(ctx, "thread", "user", 1, *got.NextCursor, "TEST.*")
	if err != nil || len(more.Messages) != 1 || more.Messages[0].ID != "a" || more.NextCursor != nil {
		t.Fatal(err)
	}
}

// Optional Android integration with synthetic data on the encrypted loopback gateway.
func TestEncryptedBodyFixture(t *testing.T) {
	ready := os.Getenv("FILO_BODY_FIXTURE_READY")
	if ready == "" {
		t.Skip("opt-in isolated Android test")
	}
	f := &bodyFixture{adapterFixture: newAdapterFixture()}
	f.read = func(cursor string) protocol.ConversationPage {
		if cursor == "" {
			next := "older"
			activity := bodyRow("activity", "assistant", "hidden")
			activity.Activity = &protocol.Activity{Type: "thought"}
			return protocol.ConversationPage{Messages: []protocol.Message{activity}, NextCursor: &next, Queued: []protocol.QueuedInput{}}
		}
		row := bodyRow("long", "user", strings.Repeat("z", 4000)+"needle")
		row.BodyCreatedAt = 1700000000123
		return protocol.ConversationPage{Messages: []protocol.Message{row}, Queued: []protocol.QueuedInput{}}
	}
	adapter := fixtureAdapter("codex-cli", f.adapterFixture, nil)
	adapter.Sessions = f
	_, base, _ := encryptedAdapterServer(t, []Adapter{adapter}, nil)
	file, err := os.OpenFile(ready, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString(base + "/")
	if closeErr := file.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	deadline := time.Now().Add(4 * time.Minute)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(ready + ".done"); os.IsNotExist(err) {
			time.Sleep(100 * time.Millisecond)
			continue
		} else if err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatal("fixture expired")
}
