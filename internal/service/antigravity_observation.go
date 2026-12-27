package service

import (
	"context"
	"errors"

	"github.com/newo-ether/filo/internal/protocol"
)

// A standalone terminal publishes no command endpoint. A verified process
// can expose a live transcript, never send, control, uploads or other grants.
type gravityObservation interface {
	identity() string
	page(context.Context, gravityRow, string) (protocol.ConversationPage, error)
}

func (r gravityRow) observationGrant(scope string) *protocol.SessionAccess {
	if r.observer == nil {
		return nil
	}
	ref := providerIdentity(scope, r.id, r.observer.identity())
	return &protocol.SessionAccess{NativeScopeID: scope, CanonicalSessionRef: ref, Binding: ref, Capabilities: snapshotCapabilities()}
}

func (p *gravityProvider) ownerGrant(ctx context.Context, id string) (string, *protocol.SessionAccess, error) {
	d, err := p.directory(ctx)
	if err != nil {
		return "", nil, err
	}
	r, ok := d.rows[id]
	if !ok {
		return "", nil, protocol.ErrSessionGone
	}
	return d.scope, r.observationGrant(d.scope), nil
}

func (p *gravityProvider) liveCapabilities(ctx context.Context) (protocol.AdapterCapabilities, error) {
	if p.kind == "hub" {
		return gravityDesktopCapabilities(), nil
	}
	d, err := p.directory(ctx)
	if err != nil && !errors.Is(err, protocol.ErrSessionGone) {
		return snapshotCapabilities(), err
	}
	if len(d.hosts) == 0 {
		return snapshotCapabilities(), nil
	}
	return gravityCLICapabilities(), nil
}
