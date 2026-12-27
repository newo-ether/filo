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
