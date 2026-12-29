package service

import (
	"context"
	"errors"
	"slices"

	"github.com/newo-ether/filo/internal/protocol"
)

// Preserve the original ask/full wire values for older clients. Labels and
// selectable modes follow the host's permission registry, including changes
// while it is running. Do not alias experimental Auto to Codex Guardian.
func harnessMode(preset string) string {
	switch preset {
	case "read-only", "auto":
		return preset
	case "workspace-write":
		return "ask"
	case "danger-full-access":
		return "full"
	}
	return ""
}

func harnessPreset(mode string) string {
	switch mode {
	case "read-only", "auto":
		return mode
	case "ask":
		return "workspace-write"
	case "full":
		return "danger-full-access"
	}
	return ""
}

// Older owners without a catalog only recognize ask and full.
func harnessPermissionMode(mode string, hasCatalog bool) bool {
	return harnessPreset(mode) != "" && (hasCatalog || mode == "ask" || mode == "full")
}

func (h nativeHost) supportsPermission(mode string) bool {
	catalog := h.permissionCatalog
	return harnessPermissionMode(mode, catalog != nil) &&
		(catalog == nil || slices.Contains(catalog.Modes, harnessPreset(mode)))
}

func (p *harnessProvider) liveCapabilities(ctx context.Context) (protocol.AdapterCapabilities, error) {
	caps := p.capabilities()
	if p.pool == nil {
		return caps, nil
	}
	hosts, _, err := p.pool.hosts(ctx)
	if errors.Is(err, protocol.ErrSessionGone) {
		// A live-only owner has exited normally. Preserve the idle terminal route.
		return snapshotCapabilities(), nil
	}
	if err != nil {
		return snapshotCapabilities(), err
	}
	return harnessHostCapabilities(caps, hosts), nil
}

func harnessHostCapabilities(caps protocol.AdapterCapabilities, hosts []nativeHost) protocol.AdapterCapabilities {
	catalog := &protocol.PermissionCatalog{Modes: []string{}}
	for _, mode := range []string{"read-only", "ask", "full", "auto"} {
		if len(hosts) > 0 && !slices.ContainsFunc(hosts, func(h nativeHost) bool { return !h.supportsPermission(mode) }) {
			catalog.Modes = append(catalog.Modes, mode)
		}
	}
	// An ambiguous destination can still browse. It cannot create a chat.
	for _, h := range hosts {
		if h.storeID != hosts[0].storeID {
			caps.Create = false
		}
	}
	if caps.Create && len(hosts) > 0 && hosts[0].permissionCatalog != nil {
		if m := harnessMode(hosts[0].permissionCatalog.Default); slices.Contains(catalog.Modes, m) {
			catalog.Default = m
		}
	}
	caps.PermissionCatalog = catalog
	caps.Controls.Permission = len(catalog.Modes) != 0
	return caps
}
