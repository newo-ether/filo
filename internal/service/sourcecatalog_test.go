package service

import (
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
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

func TestRegisteredFamilyPolicies(t *testing.T) {
	caps := protocol.AdapterCapabilities{Controls: &protocol.SessionControls{Permission: true}}
	for id, profile := range sourceProfiles {
		a := sourceAdapter(id, Adapter{Sessions: newAdapterFixture()})
		if a.ID != id || a.Origin == "" || a.Family == "" || a.Sessions == nil {
			t.Fatalf("incomplete registered adapter %q", id)
		}
		v := adapterView{adapterSurface: &adapterSurface{Adapter: a}, Capabilities: caps}
		codex := id == codexDesktopSource || id == codexCLISource
		harness := id == "deepseek-harness" || id == "deepseek-desktop" || id == serviceHarnessID
		want := observedSendAndCreate
		switch id {
		case codexDesktopSource, codexCLISource, elevatedTerminalID:
			want = exactReceipts
		case claudeCodeSource, claudeDesktopSource:
			want = observedSend
		}
		if (profile.catalogRef != nil) != codex || profile.summarizeResults != (id == "agora-desktop") || profile.receipts != want {
			t.Fatalf("wrong compatibility rule for %s", id)
		}
		if v.permitsMode("guardian") != codex || v.permitsMode("ask") != (codex || harness) ||
			v.permitsMode("full") != (codex || harness) || v.permitsMode("read-only") || v.permitsMode("auto") {
			t.Fatalf("wrong legacy modes for %s", id)
		}
		v.Capabilities.PermissionCatalog = &protocol.PermissionCatalog{Modes: []string{"auto", "guardian"}}
		if v.permitsMode("auto") != harness || v.permitsMode("guardian") != codex || v.permitsMode("ask") {
			t.Fatalf("wrong explicit modes for %s", id)
		}
	}
}
