package service

import (
	"fmt"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

func TestLocalCatalogWindowAndNativeCursorDomains(t *testing.T) {
	// Row 50 is hidden. Row 51 identifies the inclusive continuation.
	var h []harnessSession
	g := gravityDirectory{scope: "store", rows: map[string]gravityRow{}}
	for i := range 52 {
		id := fmt.Sprintf("s%02d", i)
		h = append(h, harnessSession{SessionID: id, Blank: i == 50, Running: i == 51})
		r := gravityRow{id: id, host: gravityHost{identity: "live"}}
		r.StepCount, r.Status = 1, "CASCADE_RUN_STATUS_IDLE"
		if i == 50 {
			r.StepCount = 0
		}
		if i == 51 {
			r.Status = "CASCADE_RUN_STATUS_WAITING"
		}
		g.rows[id] = r
	}
	h[51].Question = &harnessQuestion{ID: "pending", Approval: true}
	for name, read := range map[string]func(string) (protocol.SessionPage, error){
		"harness": func(cursor string) (protocol.SessionPage, error) { return harnessCatalog(h, cursor) },
		"gravity": func(cursor string) (protocol.SessionPage, error) { return g.catalog("cli", cursor) },
	} {
		t.Run(name, func(t *testing.T) {
			first, err := read("")
			if err != nil || len(first.Sessions) != 50 || first.Sessions[0].ID != "s00" || first.Sessions[49].ID != "s49" ||
				len(first.Statuses) != 0 || first.NextCursor == nil || *first.NextCursor != "s51" {
				t.Fatalf("first window: %v, %d rows, cursor %v", err, len(first.Sessions), first.NextCursor)
			}
			tail, err := read(*first.NextCursor)
			if err != nil || len(tail.Sessions) != 1 || tail.Sessions[0].ID != "s51" || tail.NextCursor != nil ||
				len(tail.Statuses) != 1 || tail.Statuses[0].ID != "s51" {
				t.Fatal("wrong continuation", tail, err)
			}
			if _, err := read("gone"); err == nil {
				t.Fatal("lost cursor restarted catalog")
			}
			filtered, err := read("s50")
			if name == "gravity" {
				if err == nil || tail.Sessions[0].Access == nil || tail.Sessions[0].Access.NativeScopeID != "store" {
					t.Fatal("accepted hidden cascade or lost live grant")
				}
			} else if err != nil || len(filtered.Sessions) != 1 || filtered.Sessions[0].ID != "s51" ||
				!tail.Statuses[0].Approval || tail.Statuses[0].RequestID != "pending" {
				t.Fatal("hidden Harness anchor or prompt lost")
			}
		})
	}
}

func TestLocalCatalogPreservesNativePrecisionAndParentAcrossCursor(t *testing.T) {
	d := gravityDirectory{rows: map[string]gravityRow{}}
	for i, id := range []string{"a", "z"} {
		d.rows[id] = gravityRow{id: id, gravitySummary: gravitySummary{LastModifiedTime: time.Unix(10, int64(i))}}
	}
	page, err := d.catalog("hub", "")
	if err != nil || len(page.Sessions) != 2 || page.Sessions[0].ID != "z" || page.Sessions[1].ID != "a" ||
		page.Sessions[0].UpdatedAt != page.Sessions[1].UpdatedAt {
		t.Fatal("sorted on rounded timestamp", page, err)
	}
	rows := []harnessSession{{SessionID: "child", ParentSessionID: "parent"}, {SessionID: "parent", Blank: true}}
	page, err = harnessCatalog(rows, "parent")
	if err != nil || len(page.Sessions) != 1 || page.Sessions[0].ID != "parent" {
		t.Fatal("lost parent referenced before cursor", page, err)
	}
}
