package claude

import (
	"context"
	"errors"
	"sort"

	"github.com/newo-ether/filo/internal/protocol"
)

// HistoryBoundary describes live observations. Persisted history uses its own
// signed cursor and a source-qualified native transcript path.
const HistoryBoundary = "observed-since-registration"

func (a *Adapter) List(ctx context.Context, cursor string) (protocol.SessionPage, error) {
	if err := ctx.Err(); err != nil {
		return protocol.SessionPage{}, err
	}
	if cursor != "" {
		return protocol.SessionPage{}, errors.New("Claude Mod catalog has no older page")
	}
	a.refreshCatalog(ctx)
	a.mu.Lock()
	a.pruneLocked()
	titles := make([]string, 0, len(a.registrations))
	for id := range a.registrations {
		titles = append(titles, id)
	}
	a.mu.Unlock()
	for _, id := range titles {
		a.refreshTitle(ctx, id)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pruneLocked()
	page := protocol.SessionPage{Sessions: []protocol.Session{}}
	registered := make(map[string]bool, len(a.registrations))
	shown := make(map[string]bool, len(a.registrations)+len(a.catalog))
	ids := make([]string, 0, len(a.registrations))
	for id := range a.registrations {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		r := a.registrations[id]
		// Routing uses the native host identity whenever the roster proves one;
		// an unproven registration keeps its engine UUID as the row identity.
		displayID := id
		if host, ok := a.engineToHost[id]; ok {
			displayID = host
		}
		registered[id] = true
		shown[displayID] = true
		access := a.accessLocked(r)
		status := r.status
		if r.frontHook() != nil {
			status = "active"
		}
		// A live terminal registration is authoritative even before the first
		// message. Only the Desktop catalog classifies stored empty drafts.
		draft := false
		if entry, ok := a.catalogLocked(displayID); r.origin == "desktop" && ok && entry.EngineID == id {
			draft = entry.Draft && catalogStatus(entry) == "idle"
		}
		draft = draft && !r.dropped && len(r.rows) == 0 && len(r.inputs) == 0 && r.currentApproval() == nil && r.activeTurn == "" &&
			r.completedTurn == "" && (r.contextTokens == nil || *r.contextTokens == 0)
		page.Sessions = append(page.Sessions, protocol.Session{ID: displayID, Draft: draft,
			Title: observedTitle(r), Cwd: r.cwd,
			UpdatedAt: float64(r.updated.Unix()), Status: protocol.Known(&status), Access: &access})
	}
	for _, entry := range a.catalog {
		if entry.EngineID != "" && registered[entry.EngineID] || shown[entry.HostID] {
			continue
		}
		shown[entry.HostID] = true
		status := catalogStatus(entry)
		updated := float64(0)
		if !entry.LastActivity.IsZero() {
			updated = float64(entry.LastActivity.Unix())
		}
		// A catalog row carries no execution access of its own; the source
		// layer resolves its bounded grant through CatalogAccess.
		page.Sessions = append(page.Sessions, protocol.Session{ID: entry.HostID, Draft: entry.Draft,
			Title: protocol.Text(entry.Title), Cwd: entry.Cwd,
			UpdatedAt: updated, Status: protocol.Known(&status)})
	}
	sort.Slice(page.Sessions, func(i, j int) bool { return page.Sessions[i].ID < page.Sessions[j].ID })
	return page, nil
}

func (a *Adapter) Access(ctx context.Context, id string) (protocol.SessionAccess, error) {
	return a.CatalogAccess(ctx, id)
}

func (a *Adapter) ValidateAccess(ctx context.Context, id, binding string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	engine, _, err := a.resolveLocked(id)
	if err != nil {
		return err
	}
	if engine != "" {
		if r := a.registrations[engine]; r != nil && binding != "" && binding == r.nonce {
			return nil
		}
		return errors.New("Claude Mod native access binding changed")
	}
	if anchor := a.desktopAnchorLocked(); anchor != nil && binding != "" && binding == anchor.nonce && binding == a.catalogAnchor {
		return nil
	}
	return errors.New("Claude Desktop catalog access binding changed")
}

func (a *Adapter) Read(ctx context.Context, id, cursor string, activity bool, excludedTurns []string) (protocol.ConversationPage, error) {
	if err := ctx.Err(); err != nil {
		return protocol.ConversationPage{}, err
	}
	if len(excludedTurns) != 0 {
		return protocol.ConversationPage{}, errors.New("Claude observed rows have no proven native turn association")
	}
	engine, entry, err := a.resolveID(ctx, id)
	if err != nil {
		return protocol.ConversationPage{}, err
	}
	if entry != nil {
		// A listing-only row has no live observations; its history is the
		// bounded native transcript alone.
		return a.readCatalog(ctx, *entry, cursor, activity)
	}
	id = engine
	a.discoverDesktopTranscript(ctx, id)
	a.refreshTitle(ctx, id)
	a.mu.Lock()
	r, err := a.findLocked(id)
	if err != nil {
		a.mu.Unlock()
		return protocol.ConversationPage{}, err
	}
	snapshot := transcriptSnapshot{path: r.transcript, nonce: r.nonce, origin: r.origin, registered: r.registered}
	a.mu.Unlock()
	history := transcriptPage{includeLive: true}
	// Native timestamps bound history to this registration. Live rows keep
	// their native identity and never acquire a turn by event order.
	if snapshot.path != "" {
		history, err = a.readTranscript(ctx, id, cursor, activity, snapshot)
		if err != nil {
			if cursor != "" {
				return protocol.ConversationPage{}, err
			}
			// Native lifecycle metadata can arrive before the transcript exists.
			// Optional history must not hide established live observations.
			history = transcriptPage{includeLive: true}
		}
	} else if cursor != "" {
		return protocol.ConversationPage{}, errors.New("Claude native transcript history is unavailable")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	r, err = a.findLocked(id)
	if err != nil || r.nonce != snapshot.nonce || r.transcript != snapshot.path {
		return protocol.ConversationPage{}, errors.New("Claude native history binding changed")
	}
	access := a.accessLocked(r)
	page := protocol.ConversationPage{Messages: []protocol.Message{}, Queued: []protocol.QueuedInput{},
		Access: &access, Runtime: runtimeView(r), NextCursor: history.NextCursor, PageCursor: history.PageCursor}
	for i := range r.inputs {
		input := &r.inputs[i]
		// An accepted prompt waits in the native queue until the engine takes it.
		if input.Receipt.State == "submitted" {
			page.Queued = append(page.Queued, protocol.QueuedInput{ID: "filo-input-" + input.CommandID,
				ClientID: input.ClientID, Text: protocol.Text(input.Text)})
		}
		page.InputReceipts = append(page.InputReceipts, input.Receipt)
	}
	if !history.includeLive {
		page.Messages = history.Messages
		return page, nil
	}
	// Persisted records are older than this registration. The live projection
	// remains authoritative for the current native turn and runtime state.
	liveIDs := make(map[string]bool)
	for _, row := range r.rows {
		liveIDs[row.UUID] = true
	}
	for _, message := range history.Messages {
		if !liveIDs[message.NativeID] {
			page.Messages = append(page.Messages, message)
		}
	}
	for _, row := range r.rows {
		if row.Activity != nil && !activity {
			continue
		}
		page.Messages = append(page.Messages, observedMessage(row))
	}
	return page, nil
}

func observedTitle(r *registration) protocol.Text {
	if r.title != nil {
		return *r.title
	}
	return protocol.Text("")
}

func runtimeView(r *registration) *protocol.Runtime {
	var active, completed *string
	if r.activeTurn != "" {
		value := r.activeTurn
		active = &value
	}
	if r.completedTurn != "" {
		value := r.completedTurn
		completed = &value
	}
	result := &protocol.Runtime{Status: r.status, ActiveTurnID: active, Question: r.currentApproval(),
		ActiveTurnHasUserMessage: protocol.Known(active != nil && r.activeHasUser), Title: r.title}
	if h := r.frontHook(); h != nil && active == nil {
		// This native prompt is the reply target only. It has no Mod stop or send grant.
		target := h.question.TurnID
		result.Status, result.ActiveTurnID = "active", &target
	}
	if r.settingsChange != nil {
		value := *r.settingsChange
		result.SettingsChange = &value
	}
	if r.model != nil {
		value := *r.model
		result.Model = &value
	}
	if r.effort != nil {
		value := *r.effort
		result.Effort = protocol.Known(&value)
	}
	if r.contextTokens != nil {
		value := *r.contextTokens
		result.ContextTokens = &value
	}
	if r.contextWindow != nil {
		value := *r.contextWindow
		result.ContextWindow = &value
	}
	if completed != nil {
		result.CompletedTurnID = protocol.Known(completed)
	}
	return result
}

func (a *Adapter) Statuses(ctx context.Context, ids []string) ([]protocol.SessionStatus, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(ids) > maxSessions {
		return nil, errors.New("Too many Claude Mod status requests")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	result := make([]protocol.SessionStatus, 0, len(ids))
	for _, id := range ids {
		engine, entry, err := a.resolveLocked(id)
		if err != nil {
			return nil, err
		}
		if entry != nil {
			status := catalogStatus(*entry)
			result = append(result, protocol.SessionStatus{ID: id, Status: &status,
				HasUnreadTurn: entry.State == "unread"})
			continue
		}
		runtime := runtimeView(a.registrations[engine])
		status := runtime.Status
		item := protocol.SessionStatus{ID: id, Status: &status,
			ActiveTurnID: runtime.ActiveTurnID, CompletedTurnID: runtime.CompletedTurnID.Value}
		if q := runtime.Question; q != nil {
			item.RequestID, item.Approval = q.ID, true
		}
		result = append(result, item)
	}
	return result, nil
}

// Attach observes a registered Mod only. It never starts/resumes a session and
// the native turn's lifetime is independent of this no-op observer lease.
func (a *Adapter) Attach(ctx context.Context, id string) (func(), error) {
	if _, err := a.Access(ctx, id); err != nil {
		return nil, err
	}
	return func() {}, nil
}

// Send uses the native Mod with submitted/observed, explicitly non-exact receipts.
// Catalog-only rows are refused: the only native wake-up path delivers a peer
// envelope, never a user message, so Filo does not send through it.
func (a *Adapter) Send(ctx context.Context, id, text, clientID string) (protocol.SendReceipt, error) {
	engine, entry, err := a.resolveID(ctx, id)
	if err != nil {
		return protocol.SendReceipt{}, err
	}
	if entry != nil {
		return protocol.SendReceipt{}, errors.New("Claude Desktop session is dormant; open it in Claude Desktop before sending")
	}
	return a.sendObserved(ctx, engine, text, clientID)
}

func (a *Adapter) Stop(ctx context.Context, id, turnID string) error {
	engine, entry, err := a.resolveID(ctx, id)
	if err != nil {
		return err
	}
	if entry != nil {
		// The catalog stop tool takes no turn identity; the native engine owns
		// which turn the abort reaches.
		return a.stopCatalog(ctx, entry.HostID)
	}
	return a.stopNative(ctx, engine, turnID)
}

func (a *Adapter) Create(context.Context, string, string, protocol.SessionSettings) (protocol.Session, protocol.SendReceipt, error) {
	return protocol.Session{}, protocol.SendReceipt{}, errors.New("Claude supports only open opted-in Mod sessions; creation is unsupported")
}

func (a *Adapter) SetModel(ctx context.Context, id, model string) error {
	return a.UpdateSettings(ctx, id, protocol.SessionSettings{Model: protocol.Known(model)})
}

func (a *Adapter) UpdateSettings(ctx context.Context, id string, settings protocol.SessionSettings) error {
	engine, entry, err := a.resolveID(ctx, id)
	if err != nil {
		return err
	}
	if entry != nil {
		return unsupported("settings")
	}
	return a.updateNativeSettings(ctx, engine, settings)
}

func (a *Adapter) Archive(ctx context.Context, id string) (string, error) {
	_, entry, err := a.resolveID(ctx, id)
	if err != nil {
		return "", err
	}
	if entry != nil {
		return a.archiveCatalog(ctx, *entry, false)
	}
	return "", unsupported("archive")
}

func (a *Adapter) Unarchive(ctx context.Context, id string) (string, error) {
	_, entry, err := a.resolveID(ctx, id)
	if err != nil {
		return "", err
	}
	if entry == nil {
		return "", unsupported("unarchive")
	}
	return a.archiveCatalog(ctx, *entry, true)
}

func unsupported(operation string) error {
	return errors.New("Claude " + operation + " is unsupported")
}
