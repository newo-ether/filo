package service

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

func gravityExample() gravityModelData {
	var d gravityModelData
	d.DefaultOverrideModelConfig.ModelOrAlias.Model = "alias-m"
	d.ClientModelConfigs = []gravityModelConfig{
		{"Gemini Helium (High)", "gemini-helium-high", gravityModelAlias{"alias-h"}},
		{"Gemini Helium (XHigh)", "gemini-helium-xhigh", gravityModelAlias{"alias-x"}},
		{"Gemini Helium (Medium)", "gemini-helium-medium", gravityModelAlias{"alias-m"}},
		{"Gemini Helium (Low)", "gemini-helium-low", gravityModelAlias{"alias-l"}},
		{"Gemini Hydrogen (High)", "gemini-4-hydrogen-high", gravityModelAlias{"hydrogen-h"}},
		{"Gemini Hydrogen (Low)", "gemini-4-hydrogen-low", gravityModelAlias{"hydrogen-l"}},
		{"Gemini Carbon", "gemini-4-carbon-disabled", gravityModelAlias{"carbon"}},
		{"Model (Preview)", "preview", gravityModelAlias{"preview-alias"}},
	}
	return d
}
func TestGravityEffortCatalogUsesNativeChoices(t *testing.T) {
	d := gravityExample()
	models := d.catalog()
	if len(models) != 4 || models[0].ID != "gemini-helium" || models[0].Name != "Gemini Helium" || !models[0].IsDefault ||
		!reflect.DeepEqual(models[0].ReasoningEfforts, []string{"low", "medium", "high", "xhigh"}) ||
		models[0].DefaultReasoningEffort.Value == nil || *models[0].DefaultReasoningEffort.Value != "medium" {
		t.Fatalf("wrong catalog: %+v", models)
	}
	if models[1].ID != "gemini-4-hydrogen" || models[1].IsDefault || *models[1].DefaultReasoningEffort.Value != "high" ||
		len(models[2].ReasoningEfforts) != 0 || models[2].ID != "gemini-4-carbon-disabled" || models[3].Name != "Model (Preview)" {
		t.Fatal("unrelated model changed")
	}
	for _, m := range d.ClientModelConfigs {
		display, ok := d.current(m.ModelOrAlias.Model)
		if !ok {
			t.Fatal(m.ModelID)
		}
		back, ok := d.choose(display.settings(), "")
		if !ok || back.alias != m.ModelOrAlias.Model {
			t.Fatal("variant did not round-trip", m.ModelID)
		}
	}
}
func TestGravityEffortPatchFollowsPendingOrNativeModel(t *testing.T) {
	d := gravityExample()
	for _, tt := range []struct{ model, effort, current, want string }{
		{"", "xhigh", "alias-h", "alias-x"},
		{"", "low", "hydrogen-h", "hydrogen-l"},
		{"gemini-4-hydrogen", "low", "", "hydrogen-l"},
		{"gemini-helium", "", "", "alias-m"},
		{"gemini-helium-medium", "", "", "alias-m"},
		{"gemini-4-carbon-disabled", "medium", "", ""},
		{"", "high", "unknown", ""},
		{"gemini-4-hydrogen", "xhigh", "", ""},
		{"gemini-helium", "bogus", "", ""},
	} {
		var s protocol.SessionSettings
		if tt.model != "" {
			s.Model = protocol.Known(tt.model)
		}
		if tt.effort != "" {
			s.Effort = protocol.Known(tt.effort)
		}
		got, ok := d.choose(s, tt.current)
		if ok != (tt.want != "") || got.alias != tt.want {
			t.Errorf("%+v got %+v ok %t", tt, got, ok)
		}
	}
	if len(gravityCLICapabilities().Settings) != 2 || !reflect.DeepEqual(gravityCLICapabilities().Settings, gravityDesktopCapabilities().Settings) {
		t.Fatal("both owners must advertise settings")
	}
}

// Exercise the encrypted public catalog and patches against a disposable
// native session. Settings are local to this worker until Send, which this
// check never calls. The exact outbound plan can be tested without inference.
func verifyGravityEfforts(t *testing.T, a Adapter, id string, models []protocol.Model,
	read func() protocol.ConversationPage, post func(string, map[string]any) []byte) {
	t.Helper()
	p, ok := a.Sessions.(*providerSurface).snapshotProvider.(*gravityProvider)
	if !ok {
		t.Fatal("effort matrix requires an Antigravity source")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	row, err := p.lookup(ctx, id)
	if err != nil {
		t.Fatal("native session unavailable")
	}
	data, err := row.host.models(ctx)
	if err != nil {
		t.Fatal("native models unavailable")
	}
	remaining := make(map[[2]string]string)
	for _, model := range models {
		for _, effort := range model.ReasoningEfforts {
			key := [2]string{model.ID, effort}
			if _, duplicate := remaining[key]; duplicate {
				t.Fatal("duplicate effort option")
			}
			remaining[key] = string(model.Name)
		}
	}
	total := len(remaining)
	previous := ""
	for _, config := range data.ClientModelConfigs {
		x := config.choice()
		if x.effort == "" {
			continue
		}
		key := [2]string{x.id, x.effort}
		if name, ok := remaining[key]; !ok || name != x.name {
			t.Fatal("missing or ambiguous effort in public catalog")
		}
		delete(remaining, key)
		patch := map[string]any{"effort": x.effort}
		if previous != x.id {
			patch["model"] = x.id
		}
		post("settings", patch)
		rt := read().Runtime
		if rt == nil || rt.SettingsChange == nil || rt.SettingsChange.State != "pending" || rt.SettingsChange.Requested != x.settings() {
			t.Fatal("pending model and effort do not round-trip")
		}
		plan, err := row.config(ctx, rt.SettingsChange.Requested)
		if err != nil || gravityPlanModel(plan) != config.ModelOrAlias.Model {
			t.Fatal("pending choice resolves to a different native plan")
		}
		previous = x.id
	}
	if total == 0 || len(remaining) > 0 {
		t.Fatal("empty matrix or options without a native plan")
	}
	t.Logf("%d exact effort plans from %d native variants", total, len(data.ClientModelConfigs))
}

func TestAntigravityCreateNeedsOneDesktopDestination(t *testing.T) {
	for n := 0; n <= 2; n++ {
		d := gravityDirectory{hosts: make([]gravityHost, n)}
		caps := d.capabilities("hub")
		if caps.Create != (n == 1) || caps.Models != (n > 0) || d.capabilities("cli").Create {
			t.Fatalf("%d owners %+v", n, caps)
		}
	}
}
