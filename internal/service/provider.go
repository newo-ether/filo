package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

// A snapshot provider owns native I/O, identity and projection. It may
// additionally implement the narrow command interfaces below. A read-only
// provider need not manufacture a command surface.
type snapshotProvider interface {
	Scope(context.Context) (string, error)
	Catalog(context.Context, string) (protocol.SessionPage, error)
	Page(context.Context, string, string) (protocol.ConversationPage, error)
}

// Private opt-in endpoints from older releases can narrow a source's
// ceiling. Only a verified native owner may opt into write operations.
type providerLimits interface {
	capabilities() protocol.AdapterCapabilities
}

// A provider can combine writable and observation-only native owners. A
// narrower grant must survive catalog, page and fresh dispatch checks.
type ownerGrantProvider interface {
	ownerGrant(context.Context, string) (string, *protocol.SessionAccess, error)
}

type providerLiveLimits interface {
	liveCapabilities(context.Context) (protocol.AdapterCapabilities, error)
}

type archiveProvider interface {
	Archive(context.Context, string) (string, error)
}
type inputProvider interface {
	Send(context.Context, string, string, string) (protocol.SendReceipt, error)
}
type stopProvider interface {
	Stop(context.Context, string, string) error
}
type modelProvider interface {
	Models(context.Context) ([]protocol.Model, error)
	UpdateSettings(context.Context, string, protocol.SessionSettings) error
}
type renameProvider interface {
	Rename(context.Context, string, string) (protocol.Session, error)
}
type createProvider interface {
	Create(context.Context, string, string, protocol.SessionSettings) (protocol.Session, protocol.SendReceipt, error)
}

type providerFactory func(string) snapshotProvider

type providerSurface struct {
	snapshotProvider
	changed func(string)
	caps    protocol.AdapterCapabilities
}

func providerAdapter(id, directory string, changed func(string, string)) Adapter {
	return providerAdapterFor(id, sourceProfiles[id].open(directory), changed)
}

// Bind the scope, capability probes and session calls to the same native owner.
func providerAdapterFor(id string, p snapshotProvider, changed func(string, string)) Adapter {
	profile := sourceProfiles[id]
	caps := profile.ceiling()
	if limited, ok := p.(providerLimits); ok {
		caps = intersectCaps(limited.capabilities(), caps)
	}
	s := &providerSurface{p, func(session string) {
		if changed != nil {
			changed(id, session)
		}
	}, caps}
	a := Adapter{ID: id, Family: profile.family, Origin: profile.origin, Scope: p.Scope, Sessions: s, Capabilities: caps,
		Status: func() AdapterStatus { return AdapterStatus{State: "connected"} }}
	if limited, ok := p.(providerLiveLimits); ok {
		a.CapabilitySource = limited.liveCapabilities
	}
	return a
}

// No cross-source continuity is inferred from equal native session IDs.
func providerIdentity(parts ...string) string {
	h := sha256.New()
	for _, s := range parts {
		h.Write([]byte{0})
		h.Write([]byte(s))
	}
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

func (s *providerSurface) grant(scope, id string, owner *protocol.SessionAccess) protocol.SessionAccess {
	if _, dynamic := s.snapshotProvider.(ownerGrantProvider); dynamic && owner != nil {
		g := *owner
		g.Capabilities = intersectCaps(g.Capabilities, s.caps)
		return g
	}
	ref := providerIdentity(scope, id)
	return protocol.SessionAccess{NativeScopeID: scope, CanonicalSessionRef: ref, Binding: ref, Capabilities: s.caps}
}
func (s *providerSurface) Access(ctx context.Context, id string) (protocol.SessionAccess, error) {
	var scope string
	var grant *protocol.SessionAccess
	var err error
	if owners, ok := s.snapshotProvider.(ownerGrantProvider); ok {
		scope, grant, err = owners.ownerGrant(ctx, id)
	} else {
		scope, err = s.Scope(ctx)
	}
	if err != nil {
		return protocol.SessionAccess{}, err
	}
	return s.grant(scope, id, grant), nil
}
func (s *providerSurface) ValidateAccess(ctx context.Context, id, binding string) error {
	if err := protocol.ValidateScope(ctx); err != nil {
		return err
	}
	scope := protocol.NativeScopeID(ctx)
	grant := s.grant(scope, id, nil)
	if _, ok := s.snapshotProvider.(ownerGrantProvider); ok {
		current, err := s.Access(ctx, id)
		if err != nil {
			return err
		}
		grant = current
	}
	if scope == "" || grant.NativeScopeID != scope || grant.Binding != binding {
		return sourceAccessChanged()
	}
	return nil
}
func (s *providerSurface) List(ctx context.Context, cursor string) (protocol.SessionPage, error) {
	scope := cachedSourceReadScope(ctx)
	if scope == "" {
		return protocol.SessionPage{}, sourceAccessChanged()
	}
	page, err := s.Catalog(protocol.WithNativeScopeID(ctx, scope), cursor)
	if err != nil {
		return protocol.SessionPage{}, err
	}
	for i, row := range page.Sessions {
		g := s.grant(scope, row.ID, row.Access)
		page.Sessions[i].Access = &g
	}
	return page, nil
}
func (s *providerSurface) Read(ctx context.Context, id, cursor string, activity bool, excluded []string) (protocol.ConversationPage, error) {
	scope := cachedSourceReadScope(ctx)
	if scope == "" || len(excluded) != 0 {
		return protocol.ConversationPage{}, sourceAccessChanged()
	}
	page, err := s.Page(protocol.WithNativeScopeID(ctx, scope), id, cursor)
	if err != nil {
		return protocol.ConversationPage{}, err
	}
	projectInputReceipts(&page)
	g := s.grant(scope, id, page.Access)
	page.Access = &g
	if page.Messages == nil {
		page.Messages = []protocol.Message{}
	}
	if page.Queued == nil {
		page.Queued = []protocol.QueuedInput{}
	}
	return page, nil
}

// Only an admitted live subscription schedules refreshes. The shared stream
// owner suppresses unchanged pages and enforces the device subscription budget.
func (s *providerSurface) Attach(ctx context.Context, id string) (func(), error) {
	if !s.caps.Live {
		return nil, sourceUnsupported()
	}
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.changed(id)
			}
		}
	}()
	return cancel, nil
}
func (s *providerSurface) Send(ctx context.Context, id, text, client string) (protocol.SendReceipt, error) {
	if p, ok := s.snapshotProvider.(inputProvider); ok && s.caps.IdleSend {
		receipt, err := p.Send(ctx, id, text, client)
		if err == nil && !validInputReceipt(receipt, client, true) {
			err = errors.New("Unconfirmed native receipt")
		}
		return receipt, err
	}
	return protocol.SendReceipt{}, sourceUnsupported()
}
func (s *providerSurface) Stop(ctx context.Context, id, turn string) error {
	if p, ok := s.snapshotProvider.(stopProvider); ok && s.caps.Stop && turn != "" {
		return p.Stop(ctx, id, turn)
	}
	return sourceUnsupported()
}
func (s *providerSurface) Models(ctx context.Context) ([]protocol.Model, error) {
	if p, ok := s.snapshotProvider.(modelProvider); ok && s.caps.Models {
		return p.Models(ctx)
	}
	return nil, sourceUnsupported()
}
func (s *providerSurface) SetModel(ctx context.Context, id, model string) error {
	return s.UpdateSettings(ctx, id, protocol.SessionSettings{Model: protocol.Known(model)})
}
func (s *providerSurface) UpdateSettings(ctx context.Context, id string, settings protocol.SessionSettings) error {
	if p, ok := s.snapshotProvider.(modelProvider); ok && len(s.caps.Settings) > 0 {
		return p.UpdateSettings(ctx, id, settings)
	}
	return sourceUnsupported()
}
func (s *providerSurface) Rename(ctx context.Context, id, title string) (protocol.Session, error) {
	if p, ok := s.snapshotProvider.(renameProvider); ok && s.caps.Rename {
		return p.Rename(ctx, id, title)
	}
	return protocol.Session{}, sourceUnsupported()
}
func (s *providerSurface) Create(ctx context.Context, text, client string, settings protocol.SessionSettings) (protocol.Session, protocol.SendReceipt, error) {
	if p, ok := s.snapshotProvider.(createProvider); ok && s.caps.Create {
		return p.Create(ctx, text, client, settings)
	}
	return protocol.Session{}, protocol.SendReceipt{}, sourceUnsupported()
}
func (s *providerSurface) Archive(ctx context.Context, id string) (string, error) {
	if p, ok := s.snapshotProvider.(archiveProvider); ok && s.caps.Archive {
		return p.Archive(ctx, id)
	}
	return "", sourceUnsupported()
}
func (s *providerSurface) Unarchive(ctx context.Context, id string) (string, error) {
	if p, ok := s.snapshotProvider.(interface {
		Unarchive(context.Context, string) (string, error)
	}); ok && s.caps.Controls != nil && s.caps.Controls.Restore {
		return p.Unarchive(ctx, id)
	}
	return "", sourceUnsupported()
}
func (s *providerSurface) DesktopControl(ctx context.Context, id, action string, input map[string]any) error {
	if p, ok := s.snapshotProvider.(desktopController); ok && s.caps.Controls != nil &&
		(action == "compact" && s.caps.Controls.Compact || action == "permission" && s.caps.Controls.Permission) {
		return p.DesktopControl(ctx, id, action, input)
	}
	return sourceUnsupported()
}
func (s *providerSurface) Answer(ctx context.Context, id string, input map[string]any) error {
	if p, ok := s.snapshotProvider.(questionSource); ok && s.caps.Controls != nil && s.caps.Controls.Answer {
		return p.Answer(ctx, id, input)
	}
	return sourceUnsupported()
}
