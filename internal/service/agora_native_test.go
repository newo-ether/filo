//go:build windows

package service

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// The opt-in fixture is a task-private DesktopRuntime with a synthetic chat.
func TestAgoraNativePipe(t *testing.T) {
	key := os.Getenv("FILO_TEST_AGORA_KEY_PATH")
	if key == "" {
		t.Skip("requires disposable DesktopRuntime fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	a := providerAdapter("agora-desktop", "", nil)
	a.Sessions.(*providerSurface).snapshotProvider.(*agoraProvider).keyPath = key
	scope, err := a.Scope(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, base, client := extendedServer(t, []string{"agora-desktop"}, []Adapter{a})
	status, raw := adapterRequest(t, client, "GET", base+"/v1/info", nil, nil)
	if status != 200 || !strings.Contains(string(raw), "agora-desktop") || !strings.Contains(string(raw), scope) {
		t.Fatalf("discovery: %d", status)
	}
	path := base + "/v1/adapters/agora-desktop/sessions"
	status, raw = adapterRequest(t, client, "GET", path, nil, nil)
	if status != 200 || !strings.Contains(string(raw), "fixture-chat") {
		t.Fatalf("catalog: %d", status)
	}
	status, raw = adapterRequest(t, client, "GET", path+"/fixture-chat?includeActivity=true", nil, nil)
	if status != 200 || !strings.Contains(string(raw), "fixture-question") || !strings.Contains(string(raw), "fixture-answer") {
		t.Fatalf("page: %d", status)
	}
	if os.Getenv("FILO_TEST_AGORA_DISPOSABLE") != "1" {
		return
	}
	const draftID = "22222222-2222-4222-8222-222222222222"
	body := map[string]any{"text": "synthetic-create", "clientId": draftID, "nativeScopeId": scope, "settings": map[string]any{"model": "Relay:a"}}
	status, raw = adapterRequest(t, client, "POST", path, body, nil)
	var receipt createSessionResponse
	if status != 201 || json.Unmarshal(raw, &receipt) != nil || receipt.Access == nil || receipt.TurnID == "" || receipt.ClientID != draftID {
		t.Fatalf("create %d %s", status, raw)
	}
	status, raw = adapterRequest(t, client, "POST", path+"/"+receipt.ID+"/rename", map[string]any{"name": "fixture-title", "accessBinding": receipt.Access.Binding}, nil)
	if status != 200 || !strings.Contains(string(raw), "fixture-title") {
		t.Fatalf("rename %d %s", status, raw)
	}
	status, raw = adapterRequest(t, client, "GET", path+"/"+receipt.ID+"?includeMetadata=true&includeActivity=true", nil, nil)
	if status != 200 || !strings.Contains(string(raw), "synthetic-create") {
		t.Fatalf("metadata %d %s", status, raw)
	}
}
