package service

import (
	"context"
	"errors"
	"strings"

	"github.com/newo-ether/filo/internal/protocol"
	"github.com/newo-ether/filo/internal/sessions"
	"github.com/newo-ether/filo/internal/uploads"
)

// privateTaskSource decorates only verified native task access. TaskSessions
// remains the execution authority and rechecks ScopeValidation at dispatch.
//
// The shim field reports the adopted desktop transport. Only the Codex Desktop
// shim endpoint joins the same native app-server Desktop owns, so an idle
// dormant session may be reopened there through the documented exact-idle
// recovery. The legacy auxiliary fallback keeps every dormant session
// read-only.
type privateTaskSource struct {
	*TaskSessions
	scope   func(context.Context) (string, error)
	shim    func() bool
	uploads *uploads.Store
}

func (s *privateTaskSource) Access(ctx context.Context, id string) (protocol.SessionAccess, error) {
	before, err := s.scope(ctx)
	if err != nil {
		return protocol.SessionAccess{}, err
	}
	access, err := s.TaskSessions.Access(ctx, id)
	if err != nil {
		return protocol.SessionAccess{}, err
	}
	after, err := s.scope(ctx)
	if err != nil || before != after {
		return protocol.SessionAccess{}, errors.New("Native account changed while reading task access")
	}
	if !access.Capabilities.Live {
		s.admitIdle(ctx, id, &access)
	}
	identity := codexReadIdentity(before, id)
	access.NativeScopeID = before
	access.CanonicalSessionRef = identity.CanonicalSessionRef
	return access, nil
}

// admitIdle grants write access on one dormant session only while the shim
// transport is adopted and the read-only native history proves the exact
// thread idle with a completed turn. Missing or failed evidence leaves the
// read-only projection untouched; it never manufactures authority. The grant
// binding derives from the task identity alone, so the catalog decoration in
// List can precompute the very same binding without any native read; the
// evidence is still re-proved on every mutation.
func (s *privateTaskSource) admitIdle(ctx context.Context, id string, access *protocol.SessionAccess) {
	if s.shim == nil || !s.shim() {
		return
	}
	if factory, ok := s.TaskSessions.factory.(*desktopConnections); ok && factory.idleBlocked(ctx, id) {
		return
	}
	page, err := s.TaskSessions.history.Read(ctx, id, "", false, nil)
	if err != nil || !sessions.RecoverableRuntime(page.Runtime) {
		return
	}
	access.Capabilities.IdleSend = true
	access.Capabilities.Settings = []string{"model", "effort", "serviceTier"}
	access.Capabilities.Models = true
	access.Capabilities.Uploads = true
	access.Capabilities.Rename, access.Capabilities.Archive = true, true
	access.Binding = desktopIdleBinding(s.TaskSessions, id)
}

func (s *privateTaskSource) CatalogAccess(ctx context.Context, id string) (protocol.SessionAccess, error) {
	scope, err := s.scope(ctx)
	if err != nil {
		return protocol.SessionAccess{}, err
	}
	return codexReadIdentity(scope, id), nil
}

func (s *privateTaskSource) ValidateAccess(ctx context.Context, id, binding string) error {
	if err := protocol.ValidateScope(ctx); err != nil {
		return err
	}
	access, err := s.Access(ctx, id)
	if err != nil {
		return err
	}
	if binding == "" || binding != access.Binding {
		if err := desktopIdleBindingMismatch(s.TaskSessions, id, binding); err != nil {
			return err
		}
		return taskAccessChanged()
	}
	return nil
}

// desktopIdleBinding is the deterministic grant one dormant idle session
// carries under the shim transport. The catalog decoration in List and
// admitIdle both derive it without a native read, so a list-row binding is
// immediately usable while every mutation still re-proves idleness first.
func desktopIdleBinding(s *TaskSessions, id string) string {
	return s.taskBinding(id, "desktop-idle")
}

// desktopIdleBindingMismatch names the refusal when a presented desktop-idle
// grant no longer matches recomputed access: the session became active, its
// idle evidence failed, or the transport fell back to legacy. The generic
// "binding changed" rejection would hide which one happened.
func desktopIdleBindingMismatch(s *TaskSessions, id, binding string) error {
	if binding != "" && binding == desktopIdleBinding(s, id) {
		return CodexRpcError("Idle session access is no longer valid; the session may have become active or its idle evidence changed. Refresh the session before continuing.", -32600)
	}
	return nil
}

// IdleBindingMismatch lets the adapter route answer a refused desktop-idle
// binding with the explicit refresh error instead of the generic rejection.
func (s *privateTaskSource) IdleBindingMismatch(ctx context.Context, id, binding string) error {
	return desktopIdleBindingMismatch(s.TaskSessions, id, binding)
}

// List decorates dormant catalog rows with the optimistic idle grant the shim
// transport can still prove at mutation time. Clients decide buttons and write
// affordances from list rows alone and never fetch a page per session, so a
// read-only row hides every write. The decoration costs no native read: the
// row binding is the very binding Access recomputes, and Send, settings and
// archive re-prove RecoverableRuntime before opening a writer. Rows already
// listed as active keep the untouched read-only projection, and the legacy
// fallback decorates nothing.
func (s *privateTaskSource) List(ctx context.Context, cursor string) (protocol.SessionPage, error) {
	page, err := s.TaskSessions.List(ctx, cursor)
	if err != nil {
		return page, err
	}
	if s.shim == nil || !s.shim() {
		return page, nil
	}
	scope, err := s.scope(ctx)
	if err != nil {
		return page, err
	}
	for i := range page.Sessions {
		row := &page.Sessions[i]
		if row.Access != nil {
			continue
		}
		if row.Status.Known && row.Status.Value != nil && *row.Status.Value == "active" {
			continue
		}
		access := codexReadIdentity(scope, row.ID)
		access.Capabilities.IdleSend = true
		access.Capabilities.Settings = []string{"model", "effort", "serviceTier"}
		access.Capabilities.Models = true
		access.Capabilities.Uploads = true
		access.Capabilities.Rename, access.Capabilities.Archive = true, true
		access.Binding = desktopIdleBinding(s.TaskSessions, row.ID)
		row.Access = &access
	}
	return page, nil
}

// mutationContext rechecks the presented binding against fresh access. An idle
// dormant session is admitted through the exact-task idle recovery with the
// access binding cleared, so TaskSessions re-proves persisted idleness from
// the native history before it opens a writer. Live sessions keep their
// existing binding and dispatch unchanged.
func (s *privateTaskSource) mutationContext(ctx context.Context, id string, recoverIdle bool) (context.Context, error) {
	access, err := s.Access(ctx, id)
	if err != nil {
		return nil, err
	}
	if binding := protocol.AccessBinding(ctx); binding != "" && binding != access.Binding {
		if err := desktopIdleBindingMismatch(s.TaskSessions, id, binding); err != nil {
			return nil, err
		}
		return nil, taskAccessChanged()
	}
	if access.Capabilities.Live {
		return ctx, nil
	}
	if !recoverIdle || !access.Capabilities.IdleSend || s.shim == nil || !s.shim() {
		return nil, taskAccessChanged()
	}
	return sessions.WithIdleRecovery(protocol.WithAccessBinding(ctx, ""), id), nil
}

func (s *privateTaskSource) Send(ctx context.Context, id, text, clientID string) (protocol.SendReceipt, error) {
	ctx, err := s.mutationContext(ctx, id, true)
	if err != nil {
		return protocol.SendReceipt{}, err
	}
	return s.TaskSessions.Send(ctx, id, text, clientID)
}

func (s *privateTaskSource) UpdateSettings(ctx context.Context, id string, settings protocol.SessionSettings) error {
	ctx, err := s.mutationContext(ctx, id, true)
	if err != nil {
		return err
	}
	return s.TaskSessions.UpdateSettings(ctx, id, settings)
}

func (s *privateTaskSource) SetModel(ctx context.Context, id, model string) error {
	ctx, err := s.mutationContext(ctx, id, true)
	if err != nil {
		return err
	}
	return s.TaskSessions.SetModel(ctx, id, model)
}

// Archive keeps the metadata path for a dormant session: with the binding
// cleared, TaskSessions follows only an already admitted executor and otherwise
// archives through the peripheral native surface of the adopted transport.
func (s *privateTaskSource) Archive(ctx context.Context, id string) (string, error) {
	ctx, err := s.mutationContext(ctx, id, true)
	if err != nil {
		return "", err
	}
	return s.TaskSessions.Archive(ctx, id)
}

// desktopCapabilitySource advertises what the adopted transport can actually
// grant. The shim endpoint joins the native app-server Desktop owns, so the
// full desktop ceiling stays available; the legacy auxiliary fallback keeps
// dormant sessions read-only and carries no attachments, because it has no
// native input path that would let an image reach the model.
func desktopCapabilitySource(shim func() bool) func(context.Context) (protocol.AdapterCapabilities, error) {
	return func(context.Context) (protocol.AdapterCapabilities, error) {
		caps := desktopSourceCapabilities(true)
		if shim == nil || !shim() {
			caps.IdleSend = false
			caps.Uploads = false
		}
		return caps, nil
	}
}

// CreateWithAttachments resolves one attachment draft into native input items
// and creates the task with them. A brand new task carries no prior binding,
// so the creation needs none of the idle recovery a dormant send requires.
func (s *privateTaskSource) CreateWithAttachments(ctx context.Context, text string, ids []string,
	clientID string, settings protocol.SessionSettings) (protocol.Session, protocol.SendReceipt, error) {
	input, err := s.attachmentInput(text, ids)
	if err != nil {
		return protocol.Session{}, protocol.SendReceipt{}, err
	}
	return s.TaskSessions.CreateWithItems(ctx, input, clientID, settings)
}

// SendWithAttachments re-proves the session grant exactly like Send, then
// resolves the attachments into the native input of that same turn.
func (s *privateTaskSource) SendWithAttachments(ctx context.Context, id, text string, ids []string,
	clientID string) (protocol.SendReceipt, error) {
	ctx, err := s.mutationContext(ctx, id, true)
	if err != nil {
		return protocol.SendReceipt{}, err
	}
	input, err := s.attachmentInput(text, ids)
	if err != nil {
		return protocol.SendReceipt{}, err
	}
	return s.TaskSessions.SendWithItems(ctx, id, input, clientID)
}

// attachmentInput resolves one attachment payload into native input items.
// Only the store may name a file: Resolve re-reads every receipt and re-derives
// every path, so a wire identity never reaches outside the upload directory.
// Images become native local-image items the model can actually see; every
// other file stays a text path reference exactly as the legacy fold carries it.
func (s *privateTaskSource) attachmentInput(text string, ids []string) ([]any, error) {
	if s.uploads == nil {
		return nil, errors.New("Attachment storage is unavailable")
	}
	files, err := s.uploads.Resolve(ids)
	if err != nil {
		return nil, err
	}
	var references []uploads.Metadata
	var images []uploads.Metadata
	for _, file := range files {
		if strings.HasPrefix(strings.ToLower(file.MIME), "image/") {
			images = append(images, file)
		} else {
			references = append(references, file)
		}
	}
	folded := uploads.References(text, references)
	if len(folded) > maxBodyBytes {
		return nil, errors.New("Message and attachment references exceed 64 KiB")
	}
	var input []any
	if strings.TrimSpace(folded) != "" {
		input = append(input, textInput(folded)...)
	}
	for _, image := range images {
		input = append(input, map[string]any{"type": "localImage", "path": image.Path})
	}
	if len(input) == 0 {
		return nil, errors.New("Attachment identities resolved to nothing")
	}
	return input, nil
}

var _ AttachmentSource = (*privateTaskSource)(nil)

func privateDesktopAdapter(surface *TaskSessions, scope func(context.Context) (string, error),
	usage func(context.Context) (protocol.AccountUsage, error), status func() AdapterStatus,
	shim func() bool, uploads *uploads.Store) Adapter {
	return Adapter{
		ID: codexDesktopSource, Family: "codex", Origin: "desktop", Scope: scope,
		Sessions: &privateTaskSource{TaskSessions: surface, scope: scope, shim: shim, uploads: uploads}, Usage: usage,
		Capabilities:     desktopSourceCapabilities(true),
		Uploads:          uploads,
		CapabilitySource: desktopCapabilitySource(shim),
		Status:           status,
	}
}
