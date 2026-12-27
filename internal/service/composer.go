package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/newo-ether/filo/internal/codex"
	"github.com/newo-ether/filo/internal/protocol"
)

type composerToolsProvider interface {
	ComposerTools(ctx context.Context, id, model string) (protocol.ComposerTools, error)
}

func (s *providerSurface) ComposerTools(ctx context.Context, id, model string) (protocol.ComposerTools, error) {
	p, ok := s.snapshotProvider.(composerToolsProvider)
	if !ok || s.caps.Controls == nil || !s.caps.Controls.Composer {
		return protocol.ComposerTools{}, sourceUnsupported()
	}
	return p.ComposerTools(ctx, id, model)
}

func (s *userSource) ComposerTools(ctx context.Context, id, model string) (result protocol.ComposerTools, err error) {
	q := url.Values{"model": {model}}
	if id != "" {
		q.Set("sessionId", id)
	}
	body, err := s.worker.call(ctx, s.path("composer-tools")+"?"+q.Encode(), nil)
	if err != nil {
		return result, err
	}
	err = json.Unmarshal(body, &result)
	return result, err
}

func composerModel(value string) bool {
	return strings.TrimSpace(value) != "" && len(value) <= 1024 && !strings.ContainsAny(value, "\r\n\x00")
}

func (v *adapterView) composerTools(w *tracking, r *http.Request) error {
	provider, ok := v.Sessions.(composerToolsProvider)
	if !ok || v.Capabilities.Controls == nil || !v.Capabilities.Controls.Composer {
		return v.unsupported(w)
	}
	ctx := r.Context()
	query := r.URL.Query()
	model, id := query.Get("model"), query.Get("sessionId")
	if len(query["model"]) != 1 || !composerModel(model) ||
		(query.Has("sessionId") && (len(query["sessionId"]) != 1 || !validSessionRef(id))) {
		return CodexRpcError("Invalid composer identity", -32602)
	}
	if id == "" {
		if !v.Capabilities.Create {
			return v.unsupported(w)
		}
	} else {
		access, err := v.access(ctx, id)
		if err != nil {
			return err
		}
		if access == nil || !access.Capabilities.History || access.Capabilities.Controls == nil ||
			!access.Capabilities.Controls.Composer {
			return v.unsupported(w)
		}
	}
	result, err := provider.ComposerTools(protocol.WithNativeScopeID(ctx, v.scope), id, model)
	if err != nil {
		return err
	}
	if err := v.check(ctx); err != nil {
		return err
	}
	if result.Model != model || result.Groups == nil || result.ToolSetTokens < 0 {
		return errors.New("Invalid native composer catalog")
	}
	return v.server.respond(w, http.StatusOK, result)
}

func parseSessionPatch(input map[string]any) (protocol.SessionSettings, error) {
	return parseAdapterSettings(input, false)
}

// Only the scoped adapter route can admit the optional composer grant. Keep the
// legacy endpoint and the Codex setting vocabulary closed to these additions.
func parseAdapterSettings(input map[string]any, draft bool) (protocol.SessionSettings, error) {
	raw, has := input["composer"]
	if !has {
		return codex.ParseSettings(input)
	}
	invalid := CodexRpcError("Invalid composer settings", -32602)
	var settings protocol.SessionSettings
	ordinary := make(map[string]any, len(input)-1)
	for key, value := range input {
		if key != "composer" {
			ordinary[key] = value
		}
	}
	if len(ordinary) != 0 {
		var err error
		settings, err = codex.ParseSettings(ordinary)
		if err != nil {
			return settings, err
		}
	}
	change, ok := raw.(map[string]any)
	expected, _ := change["expectedModel"].(string)
	if !ok || !composerModel(expected) || draft != settings.Model.Known || draft && settings.Model.Value != expected ||
		len(change) < 2 && !settings.Effort.Known && !settings.ServiceTier.Known {
		return settings, invalid
	}
	patch := &protocol.ComposerPatch{ExpectedModel: expected}
	for name, value := range change {
		switch name {
		case "expectedModel":
		case "systemPromptId":
			id, ok := value.(string)
			if !ok || id != "" && !validPromptID(id) {
				return settings, invalid
			}
			patch.SystemPromptID = &id
		case "budgetTokens":
			v, ok := value.(float64)
			if !ok || v < 1 || v > 1048576 || v != float64(int(v)) {
				return settings, invalid
			}
			n := int(v)
			patch.BudgetTokens = &n
		case "parameters":
			parameters, valid := parseGenerationParameters(value)
			if !valid {
				return settings, invalid
			}
			patch.Parameters = parameters
		case "groups":
			groups, ok := value.(map[string]any)
			if !ok || len(groups) == 0 || len(groups) > 64 {
				return settings, invalid
			}
			patch.Groups = make(map[string]bool, len(groups))
			for key, item := range groups {
				enabled, ok := item.(bool)
				if !ok || !opaquePattern.MatchString(key) || key == "terminal" || key == "web" {
					return settings, invalid
				}
				patch.Groups[key] = enabled
			}
		default:
			target := map[string]**bool{
				"budgetEnabled": &patch.BudgetEnabled, "codeExecution": &patch.CodeExecution,
				"googleSearch": &patch.GoogleSearch, "nativeSearch": &patch.NativeSearch,
				"webSearch": &patch.WebSearch, "shell": &patch.Shell,
			}[name]
			enabled, ok := value.(bool)
			if target == nil || !ok {
				return settings, invalid
			}
			*target = &enabled
		}
	}
	settings.Composer = patch
	return settings, nil
}

func parseGenerationParameters(raw any) (*protocol.GenerationParameters, bool) {
	fields, ok := raw.(map[string]any)
	if !ok || len(fields) != 6 {
		return nil, false
	}
	var p protocol.GenerationParameters
	// Null is meaningful only inside the complete editor transaction.
	for _, key := range []string{"contextWindow", "temperature", "maxTokens", "topP", "frequencyPenalty", "presencePenalty"} {
		if _, present := fields[key]; !present {
			return nil, false
		}
	}
	data, err := json.Marshal(fields)
	if err != nil || json.Unmarshal(data, &p) != nil {
		return nil, false
	}
	within := func(n *float64, low, high float64) bool { return n == nil || *n >= low && *n <= high }
	return &p, (p.ContextWindow == nil || *p.ContextWindow >= 4096 && *p.ContextWindow <= 1048576) &&
		(p.MaxTokens == nil || *p.MaxTokens > 0 && *p.MaxTokens <= 2147483647) &&
		within(p.Temperature, 0, 2) && within(p.TopP, 0, 1) &&
		within(p.FrequencyPenalty, -2, 2) && within(p.PresencePenalty, -2, 2)
}
