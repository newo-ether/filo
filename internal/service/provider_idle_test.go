package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

func TestLastLiveOwnerExited(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv("XDG_DATA_HOME", root)
	t.Setenv("USERPROFILE", root)
	t.Setenv("HOME", root)
	ids := []string{"opencode", "antigravity-cli", "deepseek-harness"}
	var adapters []Adapter
	for _, id := range ids {
		adapters = append(adapters, providerAdapter(id, root, nil))
	}
	_, base, client := extendedServer(t, ids, adapters)
	check := func(want string) {
		t.Helper()
		status, data := adapterRequest(t, client, "GET", base+"/v1/info?sourceCatalog=2", nil, nil)
		var info infoResponse
		if status != 200 || json.Unmarshal(data, &info) != nil || len(info.Sources) != len(ids) {
			t.Fatalf("discovery %d %s", status, data)
		}
		for _, d := range info.Sources {
			c := d.Capabilities
			if d.State != want || c.History || c.IdleSend || c.Create || c.Stop || c.Live || c.Models || c.Uploads || len(c.Settings) > 0 {
				t.Errorf("%s: want %s without grants, got %s", d.ID, want, d.State)
			}
			path := base + "/v1/adapters/" + d.ID + "/sessions"
			status, data = adapterRequest(t, client, "GET", path, nil, nil)
			if want == "unavailable" {
				if status == 200 {
					t.Errorf("%s unconfigured provider looked idle", d.ID)
				}
				continue
			}
			var page protocol.SessionPage
			if status != 200 || json.Unmarshal(data, &page) != nil || page.Sessions == nil || len(page.Sessions) != 0 || page.NextCursor != nil {
				t.Errorf("%s: idle list %d %s", d.ID, status, data)
			}
			if status, _ := adapterRequest(t, client, "GET", path+"?cursor=stale", nil, nil); status == 200 {
				t.Errorf("%s accepted a stale cursor", d.ID)
			}
			for _, suffix := range []string{"", "/events", "/access", "/messages"} {
				method := "GET"
				if suffix == "/messages" {
					method = "POST"
				}
				status, data = adapterRequest(t, client, method, path+"/30000000-0000-4000-8000-000000000003"+suffix, nil, nil)
				var failure struct{ Code string }
				if status != 404 || json.Unmarshal(data, &failure) != nil || failure.Code != "not_found" {
					t.Errorf("%s: old session %s %d %s", d.ID, suffix, status, data)
				}
			}
		}
	}
	check("unavailable")
	for _, id := range []string{"opencode", "deepseek-harness"} {
		dir := localPool(id).dir
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, id+".key"), make([]byte, 32), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, ".gemini", "antigravity-cli", "daemon"), 0700); err != nil {
		t.Fatal(err)
	}
	check("disconnected")
}
