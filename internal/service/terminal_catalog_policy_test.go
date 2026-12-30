package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

func TestTerminalCatalogPolicyDoesNotGrantControl(t *testing.T) {
	for _, id := range []string{"codex-cli", "codex-desktop", "claude-code", "claude-desktop", "opencode", "opencode-desktop", elevatedTerminalID, "antigravity-cli", "antigravity-desktop", "deepseek-harness", "deepseek-desktop", serviceHarnessID} {
		t.Run(id, func(t *testing.T) {
			native := newAdapterFixture()
			native.sessions = []protocol.Session{{ID: payloadSession, Draft: true, Title: "New Chat"}}
			adapter := fixtureAdapter(id, native, nil)
			root, _, _ := encryptedAdapterServer(t, []Adapter{adapter}, native)
			surf := root.adapters[id]
			view, err := surf.view(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			page, err := view.catalog(t.Context(), "")
			if err != nil {
				t.Fatal(err)
			}
			terminal := adapter.Origin == "cli"
			want := 0
			if terminal {
				want = 1
			}
			if len(page.Sessions) != want {
				t.Fatalf("%s got %d rows, want %d", adapter.Origin, len(page.Sessions), want)
			}
			if native.accessCalls != 0 {
				t.Fatal("discovery queried control")
			}
			for _, row := range page.Sessions {
				if row.Access != nil && (row.Access.Capabilities.IdleSend || row.Access.Capabilities.Stop) {
					t.Fatal("discovery granted control")
				}
			}
			data, err := json.Marshal(surf.descriptor(t.Context()).Capabilities)
			if err != nil {
				t.Fatal(err)
			}
			var caps map[string]any
			if json.Unmarshal(data, &caps) != nil || (caps["liveTerminalCatalog"] == true) != terminal {
				t.Fatalf("catalog contract mismatch for %s", id)
			}
		})
	}
}

func TestLiveEmptyCLICatalogDoesNotProbeTurns(t *testing.T) {
	f := newCLIDaemonFixture(t)
	thread := f.threads[taskSessionsTaskID].(map[string]any)
	thread["name"], thread["preview"] = "New Chat", ""
	rows, err := f.factory.catalog(t.Context())
	if err != nil || len(rows) != 1 || rows[0].Draft {
		t.Fatal(rows, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, method := range f.methods {
		if method == "thread/turns/list" || method == "thread/resume" {
			t.Fatalf("unnecessary call %s", method)
		}
	}
}

func TestTerminalCatalogWorkerNegotiation(t *testing.T) {
	for _, tc := range []struct {
		id              string
		worker, visible bool
	}{
		{"opencode", false, false},
		{"opencode", true, true},
		{"opencode-desktop", true, false},
	} {
		native := newAdapterFixture()
		native.sessions = []protocol.Session{{ID: payloadSession, Draft: true, Title: "New Chat"}}
		a := fixtureAdapter(tc.id, native, nil)
		a.forwarded = true
		caps := a.Capabilities
		caps.LiveTerminalCatalog = tc.worker
		a.CapabilitySource = func(context.Context) (protocol.AdapterCapabilities, error) { return caps, nil }
		root, _, _ := encryptedAdapterServer(t, []Adapter{a}, native)
		surf := root.adapters[tc.id]
		view, err := surf.view(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		page, err := view.catalog(t.Context(), "")
		if err != nil || (len(page.Sessions) == 1) != tc.visible || surf.descriptor(t.Context()).Capabilities.LiveTerminalCatalog != tc.visible {
			t.Fatalf("%s worker=%v visible=%v err=%v", tc.id, tc.worker, len(page.Sessions), err)
		}
	}
}
