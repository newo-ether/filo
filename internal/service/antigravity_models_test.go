package service

import (
	"reflect"
	"testing"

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
