package service

import (
	"encoding/json"
	"testing"
	"time"
)

func TestGravityDesktopDraftIsNotATitleFilter(t *testing.T) {
	row := gravityRow{}
	row.Status = "CASCADE_RUN_STATUS_IDLE"
	row.Summary = "  "
	if !row.emptyDraft() || row.session().Title != "Antigravity" {
		t.Fatal("empty native placeholder still visible")
	}
	row.Summary = "New Chat"
	if !row.emptyDraft() {
		t.Fatal("naming an empty session exposed it")
	}
	for name, change := range map[string]func(*gravityRow){
		"steps":        func(r *gravityRow) { r.StepCount = 1 },
		"input":        func(r *gravityRow) { r.LastUserInputTime = time.Unix(10, 0) },
		"input index":  func(r *gravityRow) { r.LastUserInputStepIndex = 1 },
		"running":      func(r *gravityRow) { r.Status = "CASCADE_RUN_STATUS_RUNNING" },
		"waiting":      func(r *gravityRow) { r.Status = "CASCADE_RUN_STATUS_WAITING" },
		"unrecognized": func(r *gravityRow) { r.Status = "" },
	} {
		item := row
		change(&item)
		if item.emptyDraft() {
			t.Errorf("lost %s", name)
		}
	}
}

func TestGravityContextMatchesNativeCheckpointJSON(t *testing.T) {
	for _, value := range []string{"65536", `"65536"`, `"negative"`, "0", "-2", "1.2", "null", "1e90"} {
		cfg := map[string]json.RawMessage{"checkpointConfig": json.RawMessage(`{"maxTokenLimit":` + value + "}")}
		valid := value == "65536" || value == `"65536"`
		if n := gravityContextWindow(cfg); valid && (n == nil || *n != 65536) || !valid && n != nil {
			t.Error(value)
		}
	}
}

func TestGravityTerminalPresenceKeepsZeroStepSessionOnlyForItsCurrentHost(t *testing.T) {
	const id = "12000000-0000-4000-8000-000000000001"
	r := gravityRow{id: id, host: gravityHost{identity: "first"}}
	r.Status = "CASCADE_RUN_STATUS_IDLE"
	d := gravityDirectory{scope: "scope", rows: map[string]gravityRow{id: r}}
	desktop, err := d.catalog("hub", "")
	if err != nil || len(desktop.Sessions) != 0 {
		t.Fatal("desktop draft", err)
	}
	read := func() string {
		t.Helper()
		page, err := d.catalog("cli", "")
		if err != nil || len(page.Sessions) != 1 || page.Sessions[0].ID != id ||
			page.Sessions[0].Access == nil || page.Sessions[0].Access.NativeScopeID != d.scope ||
			page.Sessions[0].Access.Capabilities.Create {
			t.Fatal("missing idle terminal or invalid grant", page, err)
		}
		return page.Sessions[0].Access.Binding
	}
	first := read()
	delete(d.rows, id)
	page, err := d.catalog("cli", "")
	if err != nil || len(page.Sessions) != 0 {
		t.Fatal("retained exited terminal", err)
	}
	r.host.identity = "second"
	d.rows[id] = r
	if first == read() {
		t.Fatal("replacement inherited the old grant")
	}
}
