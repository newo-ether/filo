package service

import (
	"github.com/newo-ether/filo/internal/claude"
	"github.com/newo-ether/filo/internal/protocol"
)

// A profile is a static ceiling, never evidence that a specific owner is live.
// A new provider supplies its own ceiling and a private session implementation.
type sourceProfile struct {
	family, origin string
	legacy         bool
	ceiling        func() protocol.AdapterCapabilities
	gatewayUploads bool
	open           providerFactory
}

var sourceProfiles = map[string]sourceProfile{
	codexDesktopSource: {"codex", "desktop", true, func() protocol.AdapterCapabilities { return desktopSourceCapabilities(true) }, true, nil},
	codexCLISource: {"codex", "cli", true, func() protocol.AdapterCapabilities {
		c := desktopSourceCapabilities(true)
		c.Create = false
		c.CodexControls = true
		return c
	}, true, nil},
	claudeCodeSource: {"claude", "cli", true, func() protocol.AdapterCapabilities {
		c := claude.ExecutionCapabilities()
		c.ActiveSend = claude.Capabilities().ActiveSend
		c.Uploads = true
		return c
	}, false, nil},
	claudeDesktopSource: {"claude", "desktop", true, claude.DesktopCapabilities, false, nil},
}

// Translate older native implementations once, at admission. New sources
// have no implicit control permissions.
func withControls(id string, c protocol.AdapterCapabilities) protocol.AdapterCapabilities {
	if c.Controls != nil {
		return c
	}
	codex := id == codexDesktopSource || id == codexCLISource && c.CodexControls && c.Live
	c.Controls = &protocol.SessionControls{
		Compact:    codex && c.IdleSend,
		Permission: codex && len(c.Settings) > 0,
		Answer:     codex && c.Live && c.ActiveSend == "native-steer",
		Restore:    id == claudeDesktopSource && c.Archive,
	}
	return c
}

func (info *infoResponse) addSources(descriptors []protocol.AdapterDescriptor) {
	info.Extensions = map[string]int{"multiAdapter": protocol.MultiAdapterVersion}
	for _, d := range descriptors {
		if sourceProfiles[d.ID].legacy {
			info.Adapters = append(info.Adapters, d)
		}
	}
	if len(info.Adapters) != len(descriptors) {
		info.Extensions["sourceCatalog"] = protocol.SourceCatalogVersion
		info.Sources = descriptors
	}
}
