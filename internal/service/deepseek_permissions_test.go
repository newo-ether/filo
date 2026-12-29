package service

import (
	"encoding/json"
	"github.com/newo-ether/filo/internal/protocol"
	"slices"
	"testing"
)

func TestHarnessMenuFollowsHostAndHonorsCapabilities(t *testing.T) {
	h := nativeHost{storeID: "app", permissionCatalog: &protocol.PermissionCatalog{Modes: []string{"read-only", "workspace-write", "danger-full-access", "unknown"}, Default: "workspace-write"}}
	c := harnessHostCapabilities(harnessCapabilities(), []nativeHost{h})
	if !slices.Equal(c.PermissionCatalog.Modes, []string{"read-only", "ask", "full"}) || c.PermissionCatalog.Default != "ask" || !c.Create {
		t.Fatalf("options %+v", c)
	}
	view := adapterView{adapterSurface: &adapterSurface{Adapter: sourceAdapter("deepseek-desktop", Adapter{})}, Capabilities: c}
	for _, mode := range c.PermissionCatalog.Modes {
		if !view.permitsMode(mode) || !h.supportsPermission(mode) || harnessMode(harnessPreset(mode)) != mode {
			t.Fatal(mode)
		}
	}
	if view.permitsMode("guardian") || view.permitsMode("auto") || view.permitsMode("unknown") {
		t.Fatal("unavailable preset admitted")
	}
	second := nativeHost{storeID: "other"}
	u := harnessHostCapabilities(harnessCapabilities(), []nativeHost{h, second})
	if u.Create || !slices.Equal(u.PermissionCatalog.Modes, []string{"ask", "full"}) || u.PermissionCatalog.Default != "" {
		t.Fatal("ambiguous creation")
	}
	h.permissionCatalog.Modes = append(h.permissionCatalog.Modes, "auto")
	if !h.supportsPermission("auto") || !slices.Contains(harnessHostCapabilities(harnessCapabilities(), []nativeHost{h}).PermissionCatalog.Modes, "auto") {
		t.Fatal("Auto missing")
	}
	if c := intersectCaps(c, snapshotCapabilities()); c.PermissionCatalog != nil || c.Controls.Permission {
		t.Fatal("read-only capability leaked presets")
	}
	view.Capabilities.Controls.Permission = false
	if view.permitsMode("full") {
		t.Fatal("metadata increased grant")
	}
}
func TestHarnessCatalogUsesExactConfiguredDefault(t *testing.T) {
	var data harnessModelCatalog
	err := json.Unmarshal([]byte(`{"default":{"provider":"second","model":"model","reasoningEffort":"high"},"groups":[{"id":"first","models":[{"id":"model","reasoning":{"defaultEffort":"invalid","efforts":[{"id":"low"}]}}]},{"id":"second","models":[{"id":"model","reasoning":{"defaultEffort":"low","efforts":[{"id":"low"},{"id":"high"}]}}]}]}`), &data)
	if err != nil {
		t.Fatal(err)
	}
	models, err := data.models()
	if err != nil || len(models) != 2 || models[0].IsDefault || models[0].DefaultReasoningEffort.Known || !models[1].IsDefault || models[1].DefaultReasoningEffort.Value == nil || *models[1].DefaultReasoningEffort.Value != "high" {
		t.Fatal(err, models)
	}
	data.Default.ReasoningEffort = "unavailable"
	models, _ = data.models()
	if v := models[1].DefaultReasoningEffort.Value; v == nil || *v != "low" {
		t.Fatal("failed native fallback")
	}
}

func TestPermissionIntersectionCannotAddOrMoveNativeModes(t *testing.T) {
	a, b := harnessCapabilities(), harnessCapabilities()
	a.PermissionCatalog = &protocol.PermissionCatalog{Modes: []string{"ask", "auto"}, Default: "auto"}
	b.PermissionCatalog = &protocol.PermissionCatalog{Modes: []string{"ask", "full"}, Default: "ask"}
	got := intersectCaps(a, b)
	if !slices.Equal(got.PermissionCatalog.Modes, []string{"ask"}) || got.PermissionCatalog.Default != "" {
		t.Fatal("stale menu modes or default survived")
	}
	b.PermissionCatalog = &protocol.PermissionCatalog{Modes: []string{"guardian"}}
	if intersectCaps(a, b).Controls.Permission || !a.Controls.Permission || !b.Controls.Permission {
		t.Fatal("disjoint catalogs or shared controls")
	}
	view := adapterView{adapterSurface: &adapterSurface{Adapter: sourceAdapter("deepseek-desktop", Adapter{})}, Capabilities: b}
	if view.permitsMode("guardian") {
		t.Fatal("DSH cannot adopt the Codex reviewer")
	}
	view.Adapter, view.Capabilities = sourceAdapter(codexDesktopSource, Adapter{}), a
	if view.permitsMode("auto") || !view.permitsMode("ask") || view.permitsMode("full") {
		t.Fatal("Codex preset validation ignored family or capability")
	}
}
