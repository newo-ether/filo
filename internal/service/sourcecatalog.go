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
	splitClient    bool
	ceiling        func() protocol.AdapterCapabilities
	gatewayUploads bool
	open           providerFactory
}

var sourceProfiles = map[string]sourceProfile{
	"antigravity-cli":     {splitClient: true, family: "antigravity", origin: "cli", ceiling: gravityCLICapabilities, open: openGravityCLI},
	"antigravity-desktop": {splitClient: true, family: "antigravity", origin: "desktop", ceiling: gravityDesktopCapabilities, open: openGravityDesktop},
	"deepseek-harness":    {family: "deepseek", origin: "cli", ceiling: liveHarnessCapabilities, open: openHarness},
	"deepseek-desktop":    {splitClient: true, family: "deepseek", origin: "desktop", ceiling: harnessCapabilities, open: openHarnessDesktop},
	"opencode":            {family: "opencode", origin: "cli", ceiling: terminalCapabilities, open: openCode},
	"opencode-desktop":    {splitClient: true, family: "opencode", origin: "desktop", ceiling: openCodeCapabilities, open: openCodeDesktop},
	"agora-desktop":       {family: "agora", origin: "desktop", ceiling: agoraCapabilities, open: openAgora},
	codexDesktopSource:    {family: "codex", origin: "desktop", legacy: true, ceiling: func() protocol.AdapterCapabilities { return desktopSourceCapabilities(true) }, gatewayUploads: true},
	codexCLISource: {family: "codex", origin: "cli", legacy: true, gatewayUploads: true, ceiling: func() protocol.AdapterCapabilities {
		c := desktopSourceCapabilities(true)
		c.Create = false
		c.CodexControls = true
		return c
	}},
	claudeCodeSource: {family: "claude", origin: "cli", legacy: true, ceiling: func() protocol.AdapterCapabilities {
		c := claude.ExecutionCapabilities()
		c.ActiveSend = claude.Capabilities().ActiveSend
		c.Uploads = true
		return c
	}},
	claudeDesktopSource: {family: "claude", origin: "desktop", legacy: true, ceiling: claude.DesktopCapabilities},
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
	if len(descriptors) == 0 {
		info.Adapters = []protocol.AdapterDescriptor{}
	}
	for _, d := range descriptors {
		if sourceProfiles[d.ID].legacy {
			info.Adapters = append(info.Adapters, d)
		}
	}
	if len(info.Adapters) != len(descriptors) {
		version := protocol.SourceCatalogV1
		for _, d := range descriptors {
			if sourceProfiles[d.ID].splitClient {
				version = protocol.SourceCatalogVersion
				break
			}
		}
		info.Extensions["sourceCatalog"] = version
		info.Sources = descriptors
	}
}
