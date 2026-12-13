package history

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func TestColdCatalogStatusUsesNewestTurnAndRecentActivity(t *testing.T) {
	f := nativeHistoryFixture(t, 1, 0)
	now := time.Now()
	add := func(turn, status string, ordinal int, started time.Time) {
		t.Helper()
		f.write(t, History, func(db *sql.DB) {
			_, err := db.Exec("INSERT INTO thread_turns VALUES(?,?,?,NULL,?,?)", "task", turn, status, started.Unix(), ordinal)
			if err != nil {
				t.Fatal(err)
			}
		})
	}
	check := func(expect string) {
		t.Helper()
		page, err := f.history.List(context.Background(), "")
		if err != nil || len(page.Sessions) != 1 {
			t.Fatal(page, err)
		}
		status := page.Sessions[0].Status.Value
		if status == nil && expect == "" {
			return
		}
		if status == nil || *status != expect {
			t.Fatalf("expected %s, got %v", expect, status)
		}
	}
	check("")
	add("old-turn", "inProgress", 1, now.Add(-time.Hour))
	check("")
	f.write(t, History, func(db *sql.DB) {
		if _, err := db.Exec("UPDATE thread_items SET created_at_ms=?", now.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	})
	check("active")
	add("ended", "completed", 2, now)
	check("idle")
	add("different", "inProgress", 3, now.Add(-time.Hour))
	check("")
	add("new", "inProgress", 4, now)
	check("active")
}
