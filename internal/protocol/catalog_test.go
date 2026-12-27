package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestVisibleCatalogPreservesSignalsAndNeverFiltersTitles(t *testing.T) {
	active, cursor := "active", "more"
	p := SessionPage{Sessions: []Session{
		{ID: "a", Title: "Custom", Draft: true}, {ID: "b", Title: "New Chat"},
		{ID: "c", Status: Known(&active), Draft: true}, {ID: "d", Draft: true},
		{ID: "agent", ParentID: "p"}, {ID: "p", Draft: true},
	}, Statuses: []SessionStatus{{ID: "a"}, {ID: "b"}, {ID: "d", RequestID: "pending"}}, NextCursor: &cursor}
	q := p.VisibleCatalog()
	if len(q.Sessions) != 5 || q.Sessions[0].ID != "b" || len(q.Statuses) != 2 || *q.NextCursor != cursor ||
		len(p.Sessions) != 6 || p.Sessions[0].ID != "a" {
		t.Fatal("wrong projection")
	}
	q = p
	q.Sessions = q.Sessions[:1]
	q.Statuses = q.Statuses[:1]
	raw, _ := json.Marshal(q.VisibleCatalog())
	if !strings.Contains(string(raw), `"sessions":[]`) || strings.Contains(strings.ToLower(string(raw)), "draft") {
		t.Fatal("empty page", string(raw))
	}
}
