package service

import (
	"context"
	"errors"
	"time"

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

func (r gravityRow) sessionGrant(scope, kind string) *protocol.SessionAccess {
	if r.observer != nil || kind != "cli" {
		return r.observationGrant(scope)
	}
	ref := providerIdentity(scope, r.id)
	return &protocol.SessionAccess{NativeScopeID: scope, CanonicalSessionRef: ref, Binding: providerIdentity(ref, r.host.identity), Capabilities: gravityCLICapabilities()}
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
	return d.scope, r.sessionGrant(d.scope, p.kind), nil
}

func (p *gravityProvider) liveCapabilities(ctx context.Context) (protocol.AdapterCapabilities, error) {
	d, err := p.directory(ctx)
	if err != nil && !errors.Is(err, protocol.ErrSessionGone) {
		return snapshotCapabilities(), err
	}
	return d.capabilities(ctx, p.kind), nil
}

func (d gravityDirectory) capabilities(ctx context.Context, kind string) protocol.AdapterCapabilities {
	if len(d.hosts) == 0 {
		return snapshotCapabilities()
	}
	if kind == "hub" && len(d.hosts) == 1 {
		// The login screen starts a live hub with a readable (often empty)
		// history. Its model catalog can still be missing. Never advertise
		// a writable draft on the strength of a listening socket alone.
		probe, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		defer cancel()
		models, err := d.hosts[0].models(probe)
		caps := gravityDesktopCapabilities()
		if err != nil || len(models.catalog()) == 0 {
			caps.Create, caps.Models, caps.Settings = false, false, []string{}
		}
		return caps
	}
	// Create requires one unambiguous owner. Existing rows retain their
	// per-conversation controls even when several owners publish models.
	return gravityCLICapabilities()
}
