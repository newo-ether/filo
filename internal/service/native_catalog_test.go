package service

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

// Smoke-test the real app's empty, logged-out, or signed-in profile without
// assuming that a particular conversation already exists. Only counts leave
// the test process. Session behavior is exercised by the fixture suite.
func TestNativeCatalogDiscovery(t *testing.T) {
	source := os.Getenv("FILO_TEST_NATIVE_SOURCE")
	if source == "" || os.Getenv("FILO_TEST_NATIVE_DISPOSABLE") != "1" {
		t.Skip("requires a disposable native owner")
	}
	if sourceProfiles[source].open == nil {
		t.Fatal("unknown native provider")
	}
	a := providerAdapter(source, t.TempDir(), nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if scope, err := a.Scope(ctx); err != nil || scope == "" {
		t.Fatal("native owner is not reachable")
	}
	_, base, client := extendedServer(t, []string{source}, []Adapter{a})
	path := base + "/v1/adapters/" + source
	code, raw := adapterRequest(t, client, "GET", path+"/sessions", nil, nil)
	var list protocol.SessionPage
	if code != http.StatusOK || json.Unmarshal(raw, &list) != nil {
		t.Fatalf("catalog: %d", code)
	}
	for _, s := range list.Sessions {
		if s.Access == nil || s.ID == "" || (sourceProfiles[source].origin == "cli" && s.Access.Capabilities.Create) {
			t.Fatal("missing identity or invalid control grant")
		}
	}
	t.Logf("%s connected and catalog read (%d sessions)", source, len(list.Sessions))
	if a.Capabilities.Models {
		status, _ := adapterRequest(t, client, "GET", path+"/models", nil, nil)
		t.Logf("model request: HTTP %d", status)
	}
}
