package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

type previewFixture struct{ composerFixture }

func (f *previewFixture) ComposerPreview(ctx context.Context, id string, spec protocol.SessionSettings) (protocol.ComposerPreview, error) {
	if protocol.NativeScopeID(ctx) != "test-desktop" || spec.Model.Value != "Relay:a" {
		return protocol.ComposerPreview{}, sourceAccessChanged()
	}
	preview := protocol.ComposerPreview{Model: "Relay:a", ActiveSystemPromptID: "global", Prompts: []protocol.PromptChoice{{ID: "global", Title: "Default"}, {ID: "demo", Title: "Demo"}}}
	if id == "" {
		if spec.Composer == nil || spec.Composer.SystemPromptID == nil || *spec.Composer.SystemPromptID != "demo" || spec.Composer.Shell == nil || *spec.Composer.Shell {
			return protocol.ComposerPreview{}, sourceAccessChanged()
		}
		preview.ContextWindow = 128000
		preview.ContextTokens = 50
		preview.ContextBreakdown = &protocol.ContextBreakdown{SystemTokens: 35, ToolTokens: 15, CompactThresholdPercent: 80}
	} else if id != "chat" || spec.Composer != nil {
		return protocol.ComposerPreview{}, sourceAccessChanged()
	}
	f.calls.Add(1)
	return preview, nil
}

func TestComposerPreviewUsesSourceScopeAndNeverCreatesAChat(t *testing.T) {
	for _, grant := range []bool{false, true} {
		native := &previewFixture{}
		adapter := providerAdapterFor("agora-desktop", native, nil)
		adapter.Capabilities.Controls.Composer = grant
		_, base, c := extendedServer(t, []string{adapter.ID}, []Adapter{adapter})
		root := base + "/v1/adapters/" + adapter.ID
		_, body := adapterRequest(t, c, "GET", root+"/sessions/chat/topology", nil, nil)
		var page protocol.TopologyPage
		if json.Unmarshal(body, &page) != nil || page.Access == nil {
			t.Fatal("missing topology")
		}
		scope := page.Access.NativeScopeID
		settings := map[string]any{"model": "Relay:a", "composer": map[string]any{"expectedModel": "Relay:a", "systemPromptId": "demo", "shell": false}}
		draft := map[string]any{"nativeScopeId": scope, "settings": settings}
		saved := map[string]any{"nativeScopeId": scope, "settings": map[string]any{"model": "Relay:a"}, "sessionId": "chat", "accessBinding": page.Access.Binding}
		for i, in := range []map[string]any{draft, saved} {
			code, raw := adapterRequest(t, c, "POST", root+"/composer-preview", in, nil)
			var v protocol.ComposerPreview
			if (code == 200) != grant || grant && (json.Unmarshal(raw, &v) != nil || len(v.Prompts) != 2 || (v.ContextTokens == 50) != (i == 0)) {
				t.Fatalf("preview %d/%d %s", i, code, raw)
			}
		}
		for _, invalid := range []map[string]any{
			{"nativeScopeId": "other", "settings": settings}, {"settings": settings},
			{"nativeScopeId": scope, "settings": settings, "sessionId": "chat", "accessBinding": page.Access.Binding},
			{"nativeScopeId": scope, "settings": saved["settings"], "sessionId": "chat"},
			{"nativeScopeId": scope, "settings": saved["settings"], "sessionId": "chat", "accessBinding": "stale"},
			{"nativeScopeId": scope, "settings": settings, "accessBinding": page.Access.Binding},
			{"nativeScopeId": scope, "settings": settings, "input": "private"},
			{"nativeScopeId": scope, "settings": settings, "sessionId": false},
		} {
			if code, _ := adapterRequest(t, c, "POST", root+"/composer-preview", invalid, nil); code == 200 {
				t.Fatal("unsafe preview")
			}
		}
		expected := int32(0)
		if grant {
			expected = 2
		}
		if native.created.Load() != 0 || native.calls.Load() != expected {
			t.Fatalf("grant=%v calls=%d", grant, native.calls.Load())
		}
	}
}

func TestPromptIDExplicitResetAndMalformedInput(t *testing.T) {
	for _, id := range []any{"", "提示词 1", nil, 12, true, "\t", "bad\x00body", strings.Repeat("a", 513)} {
		s, err := parseAdapterSettings(map[string]any{"composer": map[string]any{"expectedModel": "Relay:a", "systemPromptId": id}}, false)
		valid := id == "" || id == "提示词 1"
		if valid != (err == nil) || valid && (s.Composer.SystemPromptID == nil || *s.Composer.SystemPromptID != id) {
			t.Fatalf("id %v %v", id, err)
		}
	}
	broken := protocol.ComposerPreview{Model: "a", Prompts: []protocol.PromptChoice{{ID: "same"}, {ID: "same"}}}
	if validComposerPreview(broken, "a", true) {
		t.Fatal("duplicate identity")
	}
	broken.Prompts = broken.Prompts[:1]
	broken.ContextBreakdown = &protocol.ContextBreakdown{SystemTokens: 20, CompactThresholdPercent: 80}
	broken.ContextWindow = 128000
	broken.ContextTokens = 19
	if validComposerPreview(broken, "a", true) {
		t.Fatal("mixed sample")
	}
}
