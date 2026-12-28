package service

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestElevatedTerminalHintsAreNeverPathsAndNeverSelectAnotherOwner(t *testing.T) {
	id := "opencode-123-" + strings.Repeat("a", 24)
	store := strings.Repeat("f", 64)
	good := terminalHint{id, store}
	key := make([]byte, 32)
	check := func(pid uint32, sid string) (uint64, bool) { return 43, pid == 123 && sid == "chosen" }
	for _, bad := range []terminalHint{
		{id + ".host", store}, {"../" + id, store}, {"opencode-0-" + id[13:], store},
		{"opencode-4294967296-" + strings.Repeat("b", 24), store},
		{"deepseek-" + id[9:], store}, {id, "untrusted"}, {id + "/suffix", store},
	} {
		if _, err := admitTerminalHints([]terminalHint{bad}, "chosen", key, store, check); err == nil {
			t.Fatal("admitted invalid registration")
		}
	}
	if _, err := admitTerminalHints([]terminalHint{good, good}, "chosen", key, store, check); err == nil {
		t.Fatal("duplicate hints")
	}
	for _, sid := range []string{"other", "chosen"} {
		rows, err := admitTerminalHints([]terminalHint{good}, sid, key, store, check)
		if err != nil {
			t.Fatal(err)
		}
		if sid == "other" {
			if len(rows) != 0 {
				t.Fatal("other account admitted")
			}
			continue
		}
		if len(rows) != 1 || rows[0].pipe != "filo-"+id+"-"+store || rows[0].storeID != store {
			t.Fatal("bad identity")
		}
		p := rows[0].terminalPeer
		if !p.matches(123, check) || p.matches(124, check) || p.matches(123, func(uint32, string) (uint64, bool) { return 44, true }) {
			t.Fatal("peer validation did not pin pid and birth")
		}
	}
}

func TestElevatedTerminalRequiresExplicitDiscoveryAndOffersNoSystemFilesOrCreation(t *testing.T) {
	id := elevatedTerminalID
	native, fallback := newAdapterFixture(), newAdapterFixture()
	a := fixtureAdapter(id, native, nil)
	a.Capabilities = sourceProfiles[id].ceiling()
	if a.Capabilities.Create || !a.Capabilities.Uploads || a.Capabilities.Archive || !a.Capabilities.Controls.Answer || !a.Capabilities.Stop || sourceProfiles[id].artifacts != noArtifacts || !usesUploadStore([]string{id}) {
		t.Fatal("unexpected grants")
	}
	if len(gatewaySourceAdapters([]string{id}, nil, nil, Adapter{}, nil)) != 0 {
		t.Fatal("delegated elevated input to ordinary worker")
	}
	_, base, client := encryptedAdapterServer(t, []Adapter{a}, fallback)
	for _, q := range []string{"", "?sourceCatalog=2", "?sourceCatalog=2&serviceInstances=1", "?sourceCatalog=2&elevatedTerminals=1", "?serviceInstances=1&elevatedTerminals=1"} {
		status, body := adapterRequest(t, client, "GET", base+"/v1/info"+q, nil, nil)
		var info infoResponse
		if status != 200 || json.Unmarshal(body, &info) != nil || len(info.Sources) != 0 {
			t.Fatal("unexpected elevated source", q)
		}
	}
	status, body := adapterRequest(t, client, "GET", base+"/v1/info?sourceCatalog=2&serviceInstances=1&elevatedTerminals=1", nil, nil)
	var info infoResponse
	if status != 200 || json.Unmarshal(body, &info) != nil || len(info.Sources) != 1 || info.Sources[0].ID != id || info.Sources[0].State != "connected" {
		t.Fatal("missing elevated source", status)
	}
	status, _ = adapterRequest(t, client, "GET", base+terminalHintsPath, nil, nil)
	if status == http.StatusOK {
		t.Fatal("private registrations exposed")
	}
	status, _ = adapterRequest(t, client, "POST", base+"/v1/adapters/"+id+"/sessions", map[string]any{"nativeScopeId": info.Sources[0].NativeScopeID, "text": "first", "clientId": payloadSession}, nil)
	if status != http.StatusNotImplemented || native.dispatches != 0 || fallback.dispatches != 0 {
		t.Fatal("unexpected terminal creation", status)
	}
}
