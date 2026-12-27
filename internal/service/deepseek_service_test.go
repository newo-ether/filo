package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServiceStoreRequiresProtectedReceiptForTheSelectedIdentity(t *testing.T) {
	dir := t.TempDir()
	store := strings.Repeat("f", 64)
	file := filepath.Join(dir, ".filo-components.json")
	if serviceStoreMatches(dir, store) {
		t.Fatal("missing receipt")
	}
	receipt := `{"schema":1,"owner":"filo-service-dsh","sid":"S-1-5-18","store":"` + store + `"}`
	for _, test := range []struct {
		data string
		ok   bool
	}{
		{receipt, true},
		{"{}", false},
		{strings.Replace(receipt, store, strings.Repeat("b", 64), 1), false},
		{strings.Replace(receipt, "S-1-5-18", "S-1-5-21-000", 1), false},
		{strings.Replace(receipt, "filo-service-dsh", "filo-native-sessions", 1), false},
		{receipt + strings.Repeat(" ", 8192), false},
	} {
		if err := os.WriteFile(file, []byte(test.data), 0600); err != nil {
			t.Fatal(err)
		}
		if serviceStoreMatches(dir, store) != test.ok {
			t.Fatal("wrong receipt accepted or valid receipt rejected")
		}
	}
}

func TestServiceHarnessNeedsExplicitCatalogAndNativeOwner(t *testing.T) {
	user := fixtureAdapter("deepseek-desktop", newAdapterFixture(), nil)
	svc := fixtureAdapter(serviceHarnessID, newAdapterFixture(), nil)
	svc.Capabilities = serviceHarnessCapabilities()
	_, base, client := encryptedAdapterServer(t, []Adapter{user, svc}, nil)
	for _, test := range []struct {
		query string
		want  int
	}{
		{"", 0}, {"?serviceInstances=1", 0}, {"?sourceCatalog=2", 1},
		{"?sourceCatalog=2&serviceInstances=0", 1}, {"?sourceCatalog=2&serviceInstances=1", 2},
	} {
		status, body := adapterRequest(t, client, "GET", base+"/v1/info"+test.query, nil, nil)
		var info infoResponse
		if status != 200 || json.Unmarshal(body, &info) != nil || len(info.Sources) != test.want {
			t.Fatalf("%s: status %d, sources %d", test.query, status, len(info.Sources))
		}
		if test.want == 2 {
			d := info.Sources[1]
			if d.ID != serviceHarnessID || d.Family != "deepseek" || d.Origin != "service" || d.Capabilities.Uploads || !d.Capabilities.IdleSend || d.Capabilities.Controls == nil || !d.Capabilities.Controls.Answer || !d.Capabilities.Create {
				t.Fatalf("service descriptor %+v", d)
			}
		}
	}
	if adapters := gatewaySourceAdapters([]string{serviceHarnessID}, nil, nil, Adapter{}, nil); len(adapters) != 0 {
		t.Fatal("service cannot be delegated to user worker")
	}
	if usesUploadStore([]string{serviceHarnessID}) || sourceProfiles[serviceHarnessID].artifacts != noArtifacts {
		t.Fatal("no service filesystem delegation")
	}
	stub := servicePlaceholder(serviceHarnessID)
	if stub.Sessions != nil || stub.Capabilities.IdleSend || stub.Capabilities.Live {
		t.Fatal("user proxy gained execution")
	}
	_, base, client = encryptedAdapterServer(t, []Adapter{stub}, nil)
	code, _ := adapterRequest(t, client, "GET", base+"/v1/adapters/"+serviceHarnessID+"/sessions", nil, nil)
	if code == 200 {
		t.Fatal("user worker attached to system profile")
	}
}
