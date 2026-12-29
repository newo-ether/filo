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

func TestCatalogDraftCanBeRenamedAndNeverMasksNativeItems(t *testing.T) {
	f := nativeHistoryFixture(t, 0, 0)
	check := func(want int) {
		t.Helper()
		p, err := f.history.List(context.Background(), "")
		if err != nil || len(p.VisibleCatalog().Sessions) != want {
			t.Fatal(p, err, want)
		}
	}
	check(1)
	f.write(t, Catalog, func(db *sql.DB) {
		_, err := db.Exec(`ALTER TABLE threads ADD first_user_message TEXT DEFAULT '';
 ALTER TABLE threads ADD preview TEXT DEFAULT '';
 ALTER TABLE threads ADD tokens_used INTEGER DEFAULT 0;
 ALTER TABLE threads ADD has_user_event INTEGER DEFAULT 0;`)
		if err != nil {
			t.Fatal(err)
		}
	})
	check(0)
	f.write(t, Catalog, func(db *sql.DB) {
		if _, err := db.Exec("UPDATE threads SET first_user_message=NULL, preview=char(9,10,13,32)"); err != nil {
			t.Fatal(err)
		}
	})
	check(0)
	f.write(t, History, func(db *sql.DB) {
		if _, err := db.Exec("ALTER TABLE thread_items RENAME TO hidden_items"); err != nil {
			t.Fatal(err)
		}
	})
	check(1)
	f.write(t, History, func(db *sql.DB) {
		if _, err := db.Exec("ALTER TABLE hidden_items RENAME TO thread_items"); err != nil {
			t.Fatal(err)
		}
	})
	f.write(t, Catalog, func(db *sql.DB) {
		if _, err := db.Exec("UPDATE threads SET name='New Chat', first_user_message='hello'"); err != nil {
			t.Fatal(err)
		}
	})
	check(1)
	f.write(t, Catalog, func(db *sql.DB) {
		if _, err := db.Exec("UPDATE threads SET first_user_message=''"); err != nil {
			t.Fatal(err)
		}
	})
	f.write(t, History, func(db *sql.DB) {
		if _, err := db.Exec("INSERT INTO thread_items VALUES('task','turn','image',1,1000,'{}')"); err != nil {
			t.Fatal(err)
		}
	})
	check(1)
}
