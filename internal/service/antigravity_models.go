package service

import (
	"slices"
	"strings"

	"github.com/newo-ether/filo/internal/protocol"
)

type gravityModelConfig struct {
	Label, ModelID string
	ModelOrAlias   gravityModelAlias
}

// Every effort is a distinct native plan model. Both the catalog and the
// active conversation use this projection; only the native alias goes on the wire.
type gravityChoice struct {
	id, name, effort string
	raw, alias       string
}

var gravityEfforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

func (m gravityModelConfig) choice() gravityChoice {
	x := gravityChoice{id: m.ModelID, name: m.Label, raw: m.ModelID, alias: m.ModelOrAlias.Model}
	label, ok := strings.CutSuffix(strings.TrimSpace(m.Label), ")")
	if !ok {
		return x
	}
	i := strings.LastIndexByte(label, '(')
	if i <= 0 {
		return x
	}
	word := strings.ToLower(strings.TrimSpace(label[i+1:]))
	effort := word
	switch effort {
	case "extra high", "extra-high", "x-high", "x high":
		effort = "xhigh"
	}
	if !slices.Contains(gravityEfforts, effort) {
		return x
	}
	name := strings.TrimSpace(label[:i])
	if name == "" {
		return x
	}
	x.name, x.effort = name, effort
	// Stable family keys do not depend on catalog order or default effort.
	for _, suffix := range []string{word, effort, strings.ReplaceAll(word, " ", "-")} {
		if n := len(m.ModelID) - len(suffix) - 1; n > 0 && strings.ContainsRune("-_.:", rune(m.ModelID[n])) && strings.EqualFold(m.ModelID[n+1:], suffix) {
			x.id = m.ModelID[:n]
			return x
		}
	}
	x.id = "ag-" + providerIdentity("model", name)
	return x
}

func (x gravityChoice) settings() protocol.SessionSettings {
	s := protocol.SessionSettings{Model: protocol.Known(x.id)}
	if x.effort != "" {
		s.Effort = protocol.Known(x.effort)
	}
	return s
}

func (d gravityModelData) current(alias string) (gravityChoice, bool) {
	for _, m := range d.ClientModelConfigs {
		if alias != "" && m.ModelID != "" && m.ModelOrAlias.Model != "" && (m.ModelOrAlias.Model == alias || m.ModelID == alias) {
			return m.choice(), true
		}
	}
	return gravityChoice{}, false
}

func (d gravityModelData) catalog() []protocol.Model {
	var out []protocol.Model
	pos := map[string]int{}
	for _, m := range d.ClientModelConfigs {
		x := m.choice()
		if x.id == "" || x.raw == "" || x.name == "" || x.alias == "" {
			continue
		}
		i, found := pos[x.id]
		if !found {
			i = len(out)
			pos[x.id] = i
			out = append(out, protocol.Model{ID: x.id, Name: protocol.Text(x.name), ReasoningEfforts: []string{}})
		}
		model := &out[i]
		primary := x.alias == d.DefaultOverrideModelConfig.ModelOrAlias.Model
		model.IsDefault = model.IsDefault || primary
		if x.effort == "" {
			continue
		}
		if primary || !model.DefaultReasoningEffort.Known {
			model.DefaultReasoningEffort = protocol.Known(&x.effort)
		}
		if !slices.Contains(model.ReasoningEfforts, x.effort) {
			model.ReasoningEfforts = append(model.ReasoningEfforts, x.effort)
		}
	}
	for i := range out {
		slices.SortFunc(out[i].ReasoningEfforts, func(a, b string) int { return slices.Index(gravityEfforts, a) - slices.Index(gravityEfforts, b) })
	}
	return out
}

func (d gravityModelData) choose(s protocol.SessionSettings, current string) (gravityChoice, bool) {
	if s.ServiceTier.Known || s.Effort.Known && s.Effort.Value == "" {
		return gravityChoice{}, false
	}
	id := s.Model.Value
	if !s.Model.Known {
		if current == "" {
			current = d.DefaultOverrideModelConfig.ModelOrAlias.Model
		}
		x, ok := d.current(current)
		if !ok || !s.Effort.Known {
			return x, ok
		}
		id = x.id
	}
	var candidate gravityChoice
	for _, m := range d.ClientModelConfigs {
		x := m.choice()
		if x.alias == "" || x.name == "" || id == "" {
			continue
		}
		// Also accept the exact variant IDs held by an already connected client.
		if x.id != id && x.raw != id {
			continue
		}
		if s.Effort.Known && x.effort != s.Effort.Value {
			continue
		}
		if candidate.alias == "" || x.alias == d.DefaultOverrideModelConfig.ModelOrAlias.Model {
			candidate = x
		}
	}
	return candidate, candidate.alias != ""
}
