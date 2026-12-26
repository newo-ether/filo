package service

import (
	"github.com/newo-ether/filo/internal/protocol"
	"testing"
)

func TestCatalogPreservesLegacyProjectionAndExplicitRevocation(t *testing.T) {
	var info infoResponse
	rows := []protocol.AdapterDescriptor{{ID: codexCLISource}, {ID: "future-provider"}, {ID: claudeDesktopSource}}
	info.addSources(rows)
	if len(info.Adapters) != 2 || info.Adapters[1].ID != claudeDesktopSource || info.Extensions["sourceCatalog"] != protocol.SourceCatalogV1 || len(info.Sources) != 3 || info.Sources[1].ID != rows[1].ID {
		t.Fatal(info)
	}
	ceiling := withControls(codexDesktopSource, fixtureCaps())
	current := fixtureCaps()
	current.Controls = &protocol.SessionControls{Answer: true}
	grant := intersectCaps(withControls(codexDesktopSource, current), ceiling)
	if *grant.Controls != *current.Controls || *readOnlyCaps(grant).Controls != (protocol.SessionControls{}) {
		t.Fatal("revoked operations restored")
	}
	if *withControls("future-provider", fixtureCaps()).Controls != (protocol.SessionControls{}) {
		t.Fatal("implicit grant")
	}
}
