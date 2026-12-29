package service

import (
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

func TestScopedCatalogReconcilesLoadedAndIndexedDrafts(t *testing.T) {
	fixture := newTaskSessionsFixture(t)
	row := func(id string, draft bool, status string) protocol.Session {
		return protocol.Session{ID: id, Draft: draft, Status: protocol.Known(&status), Title: "New Chat"}
	}
	fixture.history.catalogRows(
		row("both", true, "idle"), row("disk", true, "idle"),
		row("attachment", false, "idle"), row("new-turn", true, "idle"),
	)
	fixture.metadata.setLoaded(
		row("both", true, "idle"), row("memory", true, "idle"),
		row("attachment", true, "idle"), row("new-turn", false, "active"),
	)
	page, err := fixture.sessions.List(t.Context(), "")
	if err != nil || len(page.Sessions) != 5 {
		t.Fatal(page, err)
	}
	visible := page.VisibleCatalog()
	if len(visible.Sessions) != 2 || visible.Sessions[0].ID != "new-turn" || visible.Sessions[1].ID != "attachment" {
		t.Fatal(visible)
	}
}
