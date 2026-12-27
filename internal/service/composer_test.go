package service

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

type composerFixture struct {
	actionFixture
	calls   atomic.Int32
	created atomic.Int32
}

func (f *composerFixture) Models(context.Context) ([]protocol.Model, error) {
	on := true
	return []protocol.Model{{ID: "Relay:a", Composer: &protocol.ComposerState{ComposerOptions: protocol.ComposerOptions{WebSearch: &on}}}}, nil
}
func (f *composerFixture) Page(ctx context.Context, id, cursor string) (protocol.ConversationPage, error) {
	page, err := f.actionFixture.Page(ctx, id, cursor)
	models, _ := f.Models(ctx)
	page.Runtime = &protocol.Runtime{Status: "idle", Model: &models[0].ID, Composer: models[0].Composer,
		ContextBreakdown: &protocol.ContextBreakdown{SystemTokens: 50, ToolTokens: 200, MessageTokens: 120, CompactEnabled: true, CompactThresholdPercent: 85}}
	return page, err
}
func (f *composerFixture) ComposerTools(ctx context.Context, id, model string) (protocol.ComposerTools, error) {
	if id != "" && id != "chat" || model != "Relay:a" || protocol.NativeScopeID(ctx) != "test-desktop" {
		return protocol.ComposerTools{}, sourceAccessChanged()
	}
	return protocol.ComposerTools{Model: model, ToolSetTokens: 21, Groups: []protocol.ComposerToolGroup{
		{ID: "memory", CatalogEnabled: true, Tools: []protocol.ComposerTool{{Name: "read", Description: "Read a record.", Tokens: 33}}},
	}}, nil
}

func (f *composerFixture) UpdateSettings(ctx context.Context, id string, s protocol.SessionSettings) error {
	p := s.Composer
	if protocol.NativeScopeID(ctx) != "test-desktop" || protocol.AccessBinding(ctx) == "" || id != "chat" ||
		p == nil || p.ExpectedModel != "Relay:a" || p.WebSearch == nil || *p.WebSearch || !p.Groups["memory"] ||
		p.Parameters == nil || p.Parameters.Temperature != nil || p.Parameters.MaxTokens == nil || *p.Parameters.MaxTokens != 2048 ||
		!s.ServiceTier.Known || s.ServiceTier.Value != nil {
		return sourceAccessChanged()
	}
	f.calls.Add(1)
	return nil
}

func (f *composerFixture) Create(ctx context.Context, text, client string, s protocol.SessionSettings) (protocol.Session, protocol.SendReceipt, error) {
	if s.Composer == nil || s.Composer.Shell == nil || *s.Composer.Shell || s.Model.Value != s.Composer.ExpectedModel {
		return protocol.Session{}, protocol.SendReceipt{}, sourceAccessChanged()
	}
	f.created.Add(1)
	return protocol.Session{ID: "chat"}, protocol.SendReceipt{TurnID: "turn", ClientID: client}, nil
}

func TestComposerControlsCrossEncryptedGatewayAndWorkerWithTheOriginalGrant(t *testing.T) {
	for _, allow := range []bool{true, false} {
		native := &composerFixture{}
		a := providerAdapter("agora-desktop", "", nil)
		a.Scope = native.Scope
		a.Sessions.(*providerSurface).snapshotProvider = native
		a.Capabilities.Controls.Composer = allow
		_, base, c := extendedServer(t, []string{a.ID}, []Adapter{a})
		root := base + "/v1/adapters/" + a.ID
		path := root + "/sessions/chat"
		status, raw := adapterRequest(t, c, "GET", path+"/topology", nil, nil)
		var page protocol.TopologyPage
		if status != 200 || json.Unmarshal(raw, &page) != nil || page.Access == nil || page.Access.Capabilities.Controls.Composer != allow ||
			page.Runtime.Composer == nil || !*page.Runtime.Composer.WebSearch || page.Runtime.ContextBreakdown.ToolTokens != 200 {
			t.Fatalf("topology %d %s", status, raw)
		}
		status, raw = adapterRequest(t, c, "GET", root+"/models", nil, nil)
		var catalog modelsResponse
		if status != 200 || json.Unmarshal(raw, &catalog) != nil || len(catalog.Models) != 1 || catalog.Models[0].Composer == nil {
			t.Fatalf("models %d %s", status, raw)
		}
		for _, suffix := range []string{"", "&sessionId=chat"} {
			code, body := adapterRequest(t, c, "GET", root+"/composer-tools?model=Relay%3Aa"+suffix, nil, nil)
			var tools protocol.ComposerTools
			if (code == 200) != allow || allow && (json.Unmarshal(body, &tools) != nil || len(tools.Groups) != 1 ||
				tools.Groups[0].Tools[0].Tokens != 33 || tools.ToolSetTokens != 21) {
				t.Fatalf("tools %d %s", code, body)
			}
		}
		draft := map[string]any{"text": "hi", "clientId": payloadSession, "nativeScopeId": page.Access.NativeScopeID,
			"settings": map[string]any{"model": "Relay:a", "composer": map[string]any{"expectedModel": "Relay:a", "shell": false}}}
		status, raw = adapterRequest(t, c, "POST", root+"/sessions", draft, nil)
		if (status == 201) != allow || (native.created.Load() == 1) != allow {
			t.Fatalf("create %d %s", status, raw)
		}
		params := map[string]any{"contextWindow": nil, "temperature": nil, "maxTokens": 2048, "topP": 0.3, "frequencyPenalty": nil, "presencePenalty": nil}
		patch := map[string]any{"expectedModel": "Relay:a", "parameters": params, "webSearch": false, "groups": map[string]bool{"memory": true}}
		send := func(id, binding string) int {
			body := map[string]any{"composer": patch, "serviceTier": nil, "accessBinding": binding}
			status, _ := adapterRequest(t, c, "POST", root+"/sessions/"+id+"/settings", body, nil)
			return status
		}
		if send("other", page.Access.Binding) == 200 || send("chat", "") == 200 || native.calls.Load() != 0 {
			t.Fatal("cross-session write")
		}
		if code := send("chat", page.Access.Binding); (code == 200) != allow || (native.calls.Load() == 1) != allow {
			t.Fatalf("write %d grant=%v", code, allow)
		}
	}
}

func TestComposerRejectsUnboundedAndAmbiguousPatches(t *testing.T) {
	for _, raw := range []string{
		`{"expectedModel":"x","shellEnabled":true}`, `{"expectedModel":"x","shell":null}`,
		`{"expectedModel":"x","webSearch":1}`, `{"expectedModel":"x","budgetTokens":4.5}`,
		`{"expectedModel":"x","groups":{"terminal":true}}`, `{"expectedModel":"x","groups":{"memory":null}}`,
		`{"expectedModel":"x","parameters":{"temperature":0.1}}`, `{"expectedModel":"x","parameters":{"temperature":3,"contextWindow":null,"maxTokens":null,"topP":null,"frequencyPenalty":null,"presencePenalty":null}}`,
		`{"expectedModel":"x","groups":{}}`, `{"expectedModel":" "}`, `{"nativeSearch":true}`, `{}`, `null`,
	} {
		var patch any
		if err := json.Unmarshal([]byte(raw), &patch); err != nil {
			t.Fatal(err)
		}
		if _, err := parseAdapterSettings(map[string]any{"composer": patch}, false); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	change := map[string]any{"composer": map[string]any{"expectedModel": "one", "webSearch": true}}
	if _, err := parseAdapterSettings(change, true); err == nil {
		t.Fatal("draft must explicitly select the expected model")
	}
	change["model"] = "other"
	for _, draft := range []bool{true, false} {
		if _, err := parseAdapterSettings(change, draft); err == nil {
			t.Fatal("stale or ambiguous model identity")
		}
	}
}
