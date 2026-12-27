package service

import (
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
	for name, change := range map[string]func(*gravityRow){
		"real title":   func(r *gravityRow) { r.Summary = "Antigravity" },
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
