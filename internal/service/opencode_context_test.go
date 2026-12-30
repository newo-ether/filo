package service

import (
	"context"
	"encoding/json"
	"testing"
)

type codeContextReader struct {
	sessionAPI
	fail  bool
	calls int
}

func (c *codeContextReader) request(_ context.Context, path string, _ any, out any) error {
	c.calls++
	if c.fail {
		return sourceAccessChanged()
	}
	var raw string
	switch path {
	case "model":
		raw = `{"data":[{"id":"m","providerID":"other","limit":{"context":4}},{"id":"m","providerID":"lab","limit":{"context":1048576}}]}`
	case "session?limit=50&order=desc":
		raw = `{"data":[{"id":"blank","title":"custom"},{"id":"new","title":"New Chat","parentId":"parent"},{"id":"active","time":{"busy":1}},{"id":"history","tokens":{"input":3}},{"id":"unknown"},{"id":"parent"}],"cursor":{"next":"next"}}`
	case "session/blank/message?limit=1&order=desc":
		raw = `{"data":[],"cursor":{}}`
	case "session/new/message?limit=1&order=desc":
		raw = `{"data":[{"id":"one"}],"cursor":{}}`
	default:
		return sourceAccessChanged()
	}
	return json.Unmarshal([]byte(raw), out)
}
func TestOpenCodeMeterTracksLatestNativeSampleAcrossCompact(t *testing.T) {
	var data []openCodeMessage
	if err := json.Unmarshal([]byte(`[{"type":"idle"},{"type":"assistant","tokens":{"input":727,"output":4,"reasoning":15,"cache":{"read":4864,"write":0}}},{"type":"compaction","status":"completed","tokens":{"input":34}},{"type":"assistant","tokens":{"input":341}}]`), &data); err != nil {
		t.Fatal(err)
	}
	c := &codeContextReader{}
	p := openCodeProvider{c}
	s := openCodeSession{Model: codeModelRef{ProviderID: "lab", ID: "m"}}
	ctx := context.Background()
	m := p.contextMeter(ctx, s, data)
	if m == nil || *m.Tokens != 5610 || m.Window != 1048576 {
		t.Fatalf("native context mismatch: %+v", m)
	}
	if p.contextMeter(ctx, s, data[2:]) != nil || c.calls != 1 {
		t.Fatal("pre-compact sample leaked")
	}
	s.Model.ProviderID = "missing"
	if sample := p.contextMeter(ctx, s, data); sample == nil || sample.Window != 0 || sample.Tokens == nil || *sample.Tokens != 5610 {
		t.Fatal("borrowed model limit")
	}
	c.fail = true
	if sample := p.contextMeter(ctx, s, data); sample == nil || sample.Window != 0 || sample.Tokens == nil || *sample.Tokens != 5610 {
		t.Fatal("failed optional read")
	}
	cmd, err := terminalAction("GET", "session/test/model", "", nil)
	if err != nil || cmd.SessionID != "test" || cmd.Operation != "model" {
		t.Fatal("unbound catalog")
	}
}
func TestOpenCodeCatalogChecksOnlyUnprovenSessions(t *testing.T) {
	c := &codeContextReader{}
	p := openCodeProvider{c}
	page, err := p.Catalog(context.Background(), "")
	if err != nil || len(page.Sessions) != 5 || page.Sessions[0].ID != "new" || page.Sessions[3].ID != "unknown" || page.Sessions[4].ID != "parent" ||
		len(page.Statuses) != 1 || page.NextCursor == nil || *page.NextCursor != "next" || c.calls != 4 {
		t.Fatal(page, err, c.calls)
	}
}

type openCodeTestRoster struct {
	hostsNow []nativeHost
	reads    int
}

func (r *openCodeTestRoster) hosts(context.Context) ([]nativeHost, string, error) {
	r.reads++
	return r.hostsNow, "fixture", nil
}

func TestOpenCodeLiveRouteDoesNotProbeForMessagesBeforeListing(t *testing.T) {
	ctx := context.Background()
	roster := &openCodeTestRoster{hostsNow: []nativeHost{{pipe: "owner", sessionID: "current"}}}
	p := openCodeProvider{&terminalService{roster}}
	if _, err := p.Scope(ctx); err != nil {
		t.Fatal(err)
	}
	roster.hostsNow = nil
	if p.blankSession(ctx, openCodeSession{ID: "current"}) || roster.reads != 1 {
		t.Fatal("terminal presence was followed by a separate content probe")
	}
	if _, err := p.Scope(ctx); err == nil {
		t.Fatal("disconnected owner kept its scope")
	}
	roster.hostsNow = []nativeHost{{pipe: "one", sessionID: "resumed"}, {pipe: "two", sessionID: "resumed"}}
	if _, err := p.Scope(ctx); err == nil {
		t.Fatal("ambiguous terminal owner")
	}
}
