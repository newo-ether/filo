package claude

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLiveTerminalVisibleRegardlessOfTranscriptOrActivity(t *testing.T) {
	a, _, path := transcriptFixture(t, "terminal", 0)
	check := func() {
		t.Helper()
		raw, err := a.List(context.Background(), "")
		if err != nil || len(raw.Sessions) != 1 || len(raw.VisibleCatalog().Sessions) != 1 || raw.Sessions[0].Draft {
			t.Fatalf("live terminal missing or marked draft: visible=%d err=%v", len(raw.VisibleCatalog().Sessions), err)
		}
	}
	write := func(s string) {
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check()
	write(`{"type":"custom-title","customTitle":"Project"}` + "\n")
	check()
	a.registrations[fixtureSession].activeTurn = "pending"
	check()
	a.registrations[fixtureSession].activeTurn = ""
	write("incomplete")
	check()
	write(`{"type":"custom-title","customTitle":"New Chat"}` + "\n" + transcriptFixtureRow(1, "terminal"))
	check()
	write(strings.Repeat(" ", 65537))
	check()
}

func TestDesktopDraftRequiresIdleRecord(t *testing.T) {
	a, _ := catalogFixture(t)
	for _, test := range []struct {
		data  string
		draft bool
	}{
		{`{}`, false}, {`{"completedTurns":0}`, true}, {`{"completedTurns":1}`, false}, {`{"completedTurns":0,"latestUserFrameAt":1}`, false},
		{`{"completedTurns":0,"lastAssistantUuid":"reply"}`, false}, {`{"completedTurns":0,"interruptedAwaitingPerson":true}`, false},
	} {
		if emptyDesktopRecord([]byte(test.data)) != test.draft {
			t.Fatal(test.data)
		}
	}
	records := map[string]*desktopRecordFile{catalogTestHost: {HostID: catalogTestHost, EngineID: catalogTestEngine, Draft: true}}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, state := range []string{"idle", "running", "unread"} {
		rows, _ := a.mergeCatalogLocked([]catalogEntry{{HostID: catalogTestHost, State: state}}, records, true)
		if len(rows) != 1 || rows[0].Draft != (state == "idle") {
			t.Fatalf("state %s: %+v", state, rows)
		}
	}
}

func TestDesktopCatalogContextMatchesLatestNativePrompt(t *testing.T) {
	a, nonce := catalogFixture(t)
	writeCatalogRecordWithSelection(t, catalogTestHost, catalogTestEngine, "claude-sonnet-5", "max")
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", home)
	dir := filepath.Join(home, "projects", "fixture")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	seedCatalog(t, a, fixtureSession, nonce, catalogTestListing)
	row := func(i int, usage string) string {
		s := strings.ReplaceAll(transcriptFixtureRow(i, "desktop"), fixtureSession, catalogTestEngine)
		return strings.Replace(s, `"message":{`, `"message":{"model":"claude-sonnet-5","usage":`+usage+",", 1)
	}
	first := row(1, `{"input_tokens":22}`)
	last := row(2, `{"input_tokens":380,"cache_creation_input_tokens":22,"cache_read_input_tokens":46954,"output_tokens":40}`)
	for _, tc := range []struct {
		name, tail string
		count      int
	}{
		{"prompt", last, 47356},
		{"sidechain", strings.Replace(last, `"type":"assistant"`, `"isSidechain":true,"type":"assistant"`, 1), 22},
		{"compact", last + `{"type":"system","subtype":"compact_boundary","sessionId":"` + catalogTestEngine + `"}` + "\n", -1},
		{"switch", strings.Replace(last, "claude-sonnet-5", "claude-haiku-4", 1), -1},
		{"missing", row(2, `{}`), -1},
		{"negative", row(2, `{"input_tokens":10,"cache_read_input_tokens":-1}`), -1},
		{"huge", row(2, `{"input_tokens":2147483647,"cache_read_input_tokens":1}`), -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, catalogTestEngine+".jsonl"), []byte(first+tc.tail), 0600); err != nil {
				t.Fatal(err)
			}
			page, err := a.Read(context.Background(), catalogTestHost, "", true, nil)
			if err != nil || page.Runtime == nil || page.Runtime.ContextWindow != nil {
				t.Fatalf("bad context: %v %+v", err, page.Runtime)
			}
			got := page.Runtime.ContextTokens
			if tc.count < 0 && got != nil || tc.count >= 0 && (got == nil || *got != float64(tc.count)) {
				t.Fatalf("count %v want %d", got, tc.count)
			}
		})
	}
}
