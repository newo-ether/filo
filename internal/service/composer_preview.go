package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode"

	"github.com/newo-ether/filo/internal/protocol"
)

// Preview is read-only. A POST keeps the draft settings out of URL logs.
// Never send draft text, prompt bodies, attachments or a client creation ID.
type composerPreviewProvider interface {
	ComposerPreview(context.Context, string, protocol.SessionSettings) (protocol.ComposerPreview, error)
}

func (s *providerSurface) ComposerPreview(ctx context.Context, id string, settings protocol.SessionSettings) (protocol.ComposerPreview, error) {
	p, ok := s.snapshotProvider.(composerPreviewProvider)
	if !ok || s.caps.Controls == nil || !s.caps.Controls.Composer {
		return protocol.ComposerPreview{}, sourceUnsupported()
	}
	return p.ComposerPreview(ctx, id, settings)
}

func (s *userSource) ComposerPreview(ctx context.Context, id string, settings protocol.SessionSettings) (result protocol.ComposerPreview, err error) {
	scope := protocol.NativeScopeID(ctx)
	if err = s.checkScope(ctx, scope); err != nil {
		return result, err
	}
	payload := map[string]any{"nativeScopeId": scope, "settings": createSettingsObject(settings)}
	if id != "" {
		payload["sessionId"] = id
		payload["accessBinding"] = protocol.AccessBinding(ctx)
	}
	body, err := s.worker.call(ctx, s.path("composer-preview"), payload)
	if err != nil {
		return result, err
	}
	if err = json.Unmarshal(body, &result); err != nil {
		return result, err
	}
	return result, s.checkScope(ctx, scope)
}

func (p *agoraProvider) ComposerPreview(ctx context.Context, id string, settings protocol.SessionSettings) (result protocol.ComposerPreview, err error) {
	cmd := agoraSettings(map[string]any{"op": "composer-preview", "id": id}, settings)
	_, err = p.call(ctx, cmd, &result)
	return result, err
}

func (v *adapterView) composerPreview(w *tracking, r *http.Request) error {
	p, ok := v.Sessions.(composerPreviewProvider)
	if !ok || v.Capabilities.Controls == nil || !v.Capabilities.Controls.Composer || !v.Capabilities.Models {
		return v.unsupported(w)
	}
	input, err := readBody(r)
	if err != nil {
		return CodexRpcError("Invalid composer preview", -32602)
	}
	ctx, err := v.expectedScope(r.Context(), input)
	if err != nil {
		return err
	}
	id, present := input["sessionId"]
	raw, ok := input["settings"].(map[string]any)
	var accessToken string
	if present {
		accessToken, _ = input["accessBinding"].(string)
		delete(input, "accessBinding")
	}
	delete(input, "sessionId")
	delete(input, "settings")
	if !ok || len(input) != 0 {
		return CodexRpcError("Invalid composer preview", -32602)
	}
	name, _ := id.(string)
	if present {
		if !validSessionRef(name) || len(raw) != 1 {
			return CodexRpcError("Invalid session preview", -32602)
		}
		binding, err := v.unseal("binding", name, accessToken)
		if err != nil {
			return err
		}
		access, err := v.access(ctx, name)
		if err != nil {
			return err
		}
		if access == nil || access.Binding != accessToken {
			return CodexRpcError("Native session changed; refresh session", -32600)
		}
		ctx = protocol.WithAccessBinding(ctx, binding)
		if !access.Capabilities.History || access.Capabilities.Controls == nil || !access.Capabilities.Controls.Composer {
			return v.unsupported(w)
		}
	} else if !v.Capabilities.Create {
		return v.unsupported(w)
	}
	if err := settingsAllowed(raw, v.Capabilities); err != nil {
		return err
	}
	spec, err := parseAdapterSettings(raw, true)
	if err != nil || !spec.Model.Known || !composerModel(spec.Model.Value) {
		return CodexRpcError("Invalid preview settings", -32602)
	}
	preview, err := p.ComposerPreview(ctx, name, spec)
	if err != nil {
		return err
	}
	if err := v.check(ctx); err != nil {
		return err
	}
	if !validComposerPreview(preview, spec.Model.Value, !present) {
		return errors.New("Invalid native composer preview")
	}
	return v.server.respond(w, http.StatusOK, preview)
}

func validPromptID(id string) bool {
	return id != "" && len(id) <= 512 && strings.TrimSpace(id) == id && strings.IndexFunc(id, unicode.IsControl) < 0
}

func validComposerPreview(p protocol.ComposerPreview, model string, draft bool) bool {
	if p.Model != model || p.Prompts == nil || len(p.Prompts) > 4096 {
		return false
	}
	ids := map[string]bool{}
	for _, item := range p.Prompts {
		if !validPromptID(item.ID) || ids[item.ID] || len(item.Title) > 4096 {
			return false
		}
		ids[item.ID] = true
	}
	if p.ActiveSystemPromptID != "" && !validPromptID(p.ActiveSystemPromptID) {
		return false
	}
	b := p.ContextBreakdown
	if b == nil {
		return p.ContextWindow == 0 && p.ContextTokens == 0
	}
	return draft && p.ContextWindow > 0 && p.ContextWindow <= 2147483647 && p.ContextTokens >= 0 &&
		p.ContextTokens <= 2147483647 && b.SystemTokens >= 0 && b.SystemTokens <= p.ContextTokens &&
		b.ToolTokens == p.ContextTokens-b.SystemTokens && b.MessageTokens == 0 &&
		b.CompactThresholdPercent >= 1 && b.CompactThresholdPercent <= 100
}
