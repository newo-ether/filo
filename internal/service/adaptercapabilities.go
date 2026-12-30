package service

import (
	"context"

	"github.com/newo-ether/filo/internal/protocol"
)

// currentCapabilities only removes permissions from the configured maximum.
// Failed or malformed native discovery never retains the previous advertisement.
func (a *adapterSurface) currentCapabilities(ctx context.Context) (protocol.AdapterCapabilities, error) {
	if a.CapabilitySource == nil {
		return a.Capabilities, nil
	}
	caps, err := a.CapabilitySource(ctx)
	if err == nil {
		caps, err = normalizedCaps(caps)
	}
	if err != nil {
		return protocol.AdapterCapabilities{ActiveSend: "unsupported", Settings: []string{}, HistoryMode: "bounded"}, err
	}
	current := intersectCaps(withControls(a.ID, caps), a.Capabilities)
	current.LiveTerminalCatalog = a.Capabilities.LiveTerminalCatalog && (!a.forwarded || caps.LiveTerminalCatalog)
	return current, nil
}

func (source *userSource) capabilities(ctx context.Context) (protocol.AdapterCapabilities, error) {
	descriptor, err := source.descriptor(ctx, sourceView)
	caps := descriptor.Capabilities
	if err == nil && source.attachments && (caps.Create || caps.IdleSend) &&
		(sourceProfiles[source.id].gatewayUploads || caps.Uploads) {
		caps.Uploads = true
	}
	return caps, err
}
