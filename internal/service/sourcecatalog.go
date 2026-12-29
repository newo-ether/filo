package service

import (
	"github.com/newo-ether/filo/internal/claude"
	"github.com/newo-ether/filo/internal/codex"
	"github.com/newo-ether/filo/internal/protocol"
)

type artifactAccess byte

const (
	noArtifacts artifactAccess = iota
	workspaceOnly
	workspaceAndVideoCache
	nativeAttachments
)

// Family conventions affect wire projection and compatibility only. No
// convention can raise the configured, live or per-session capability ceiling.
type sourceFamily struct {
	family           string
	catalogRef       func(scope, id string) string
	permissionMode   func(mode string, hasCatalog bool) bool
	summarizeResults bool
}

var (
	codexFamily = sourceFamily{
		family:         "codex",
		catalogRef:     codex.CanonicalSessionRef,
		permissionMode: func(mode string, _ bool) bool { return codex.PermissionPreset(mode) != nil },
	}
	deepseekFamily    = sourceFamily{family: "deepseek", permissionMode: harnessPermissionMode}
	claudeFamily      = sourceFamily{family: "claude"}
	agoraFamily       = sourceFamily{family: "agora", summarizeResults: true}
	opencodeFamily    = sourceFamily{family: "opencode"}
	antigravityFamily = sourceFamily{family: "antigravity"}
)

// Only explicit worker routes accept non-exact submission receipts. A
// provider factory or catalog entry alone does not establish that contract.
type workerReceipts byte

const (
	exactReceipts workerReceipts = iota
	observedSend
	observedSendAndCreate
)

// A profile is a static ceiling, never evidence that a specific owner is live.
// A new provider supplies its own ceiling and a private session implementation.
type sourceProfile struct {
	artifacts artifactAccess
	sourceFamily
	origin            string
	receipts          workerReceipts
	legacy            bool
	splitClient       bool
	systemOnly        bool
	ceiling           func() protocol.AdapterCapabilities
	gatewayUploads    bool
	structuredUploads bool
	open              providerFactory
}

var sourceProfiles = map[string]sourceProfile{
	"antigravity-cli": {
		splitClient: true, artifacts: workspaceOnly, sourceFamily: antigravityFamily, origin: "cli",
		ceiling: gravityCLICapabilities, receipts: observedSendAndCreate, open: openGravityCLI,
	},
	"antigravity-desktop": {
		splitClient: true, artifacts: workspaceOnly, sourceFamily: antigravityFamily, origin: "desktop",
		ceiling: gravityDesktopCapabilities, receipts: observedSendAndCreate, open: openGravityDesktop,
	},
	serviceHarnessID: {
		systemOnly: true, splitClient: true, artifacts: noArtifacts, sourceFamily: deepseekFamily, origin: "service",
		ceiling: serviceHarnessCapabilities, receipts: observedSendAndCreate, open: openServiceHarness,
	},
	"deepseek-harness": {
		artifacts: workspaceOnly, sourceFamily: deepseekFamily, origin: "cli",
		ceiling: liveHarnessCapabilities, receipts: observedSendAndCreate, open: openHarness,
	},
	"deepseek-desktop": {
		splitClient: true, artifacts: workspaceOnly, sourceFamily: deepseekFamily, origin: "desktop",
		ceiling: harnessCapabilities, receipts: observedSendAndCreate, open: openHarnessDesktop,
	},
	"opencode": {
		artifacts: workspaceOnly, sourceFamily: opencodeFamily, origin: "cli",
		ceiling: terminalCapabilities, receipts: observedSendAndCreate, open: openCode,
	},
	elevatedTerminalID: {
		artifacts: noArtifacts, systemOnly: true, splitClient: true, sourceFamily: opencodeFamily, origin: "cli",
		ceiling: terminalCapabilities,
	},
	"opencode-desktop": {
		splitClient: true, artifacts: workspaceOnly, sourceFamily: opencodeFamily, origin: "desktop",
		ceiling: openCodeCapabilities, receipts: observedSendAndCreate, open: openCodeDesktop,
	},
	"agora-desktop": {
		sourceFamily: agoraFamily, origin: "desktop",
		ceiling: agoraCapabilities, receipts: observedSendAndCreate, open: openAgora, structuredUploads: true, artifacts: nativeAttachments,
	},
	codexDesktopSource: {
		sourceFamily: codexFamily, artifacts: workspaceAndVideoCache, origin: "desktop", legacy: true,
		ceiling: func() protocol.AdapterCapabilities { return desktopSourceCapabilities(true) }, gatewayUploads: true,
	},
	codexCLISource: {
		sourceFamily: codexFamily, artifacts: workspaceOnly, origin: "cli", legacy: true, gatewayUploads: true,
		ceiling: func() protocol.AdapterCapabilities {
			c := desktopSourceCapabilities(true)
			c.Create = false
			c.CodexControls = true
			return c
		}},
	claudeCodeSource: {
		sourceFamily: claudeFamily, receipts: observedSend, origin: "cli", legacy: true,
		ceiling: func() protocol.AdapterCapabilities {
			c := claude.ExecutionCapabilities()
			c.ActiveSend = claude.Capabilities().ActiveSend
			c.Controls = claude.Capabilities().Controls
			c.Uploads = true
			return c
		}},
	claudeDesktopSource: {
		sourceFamily: claudeFamily, receipts: observedSend, origin: "desktop", legacy: true,
		ceiling: claude.DesktopCapabilities,
	},
}

// Build both sides of the private worker boundary from the same registered
// identity. configureAdapters and worker discovery still validate their inputs.
func sourceAdapter(id string, a Adapter) Adapter {
	profile := sourceProfiles[id]
	a.ID, a.Family, a.Origin = id, profile.family, profile.origin
	return a
}

func usesUploadStore(ids []string) bool {
	for _, id := range ids {
		if profile, known := sourceProfiles[id]; known && profile.ceiling().Uploads {
			return true
		}
	}
	return false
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
