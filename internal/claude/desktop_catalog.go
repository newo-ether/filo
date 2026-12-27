package claude

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/newo-ether/filo/internal/protocol"
)

// The Desktop catalog is the native session listing behind one anchor
// registration. Rows are observation data with a bounded native control grant;
// the anchor itself remains an ordinary registered session.
const (
	desktopToolPrefix      = "mcp__ccd_session_mgmt__"
	catalogReadTimeout     = 5 * time.Second
	catalogMutationTimeout = 18 * time.Second
	catalogRefreshTTL      = 10 * time.Second
	catalogGrace           = 30 * time.Second
	maxCatalogRows         = 256
	catalogHistoryNonce    = "desktop-catalog-history"
	catalogToolTextMax     = 64 << 10
)

// catalogCutoff keeps every persisted record inside the catalog history window:
// a catalog read has no registration boundary of its own to enforce.
var catalogCutoff = time.Date(2999, 1, 1, 0, 0, 0, 0, time.UTC)

var errDesktopToolUnconfirmed = errors.New("Claude Desktop catalog outcome unconfirmed; request was not replayed")

// desktopToolResult is the native outcome of one whitelisted catalog tool.
type desktopToolResult struct {
	Status string  `json:"status"`
	Reason string  `json:"reason,omitempty"`
	Text   string  `json:"text,omitempty"`
	Title  *string `json:"title,omitempty"`
}

// catalogEntry is one native listing or record row. seen bounds how long a row
// survives without native confirmation once its anchor is gone.
type catalogEntry struct {
	HostID, Title, Cwd, EngineID, State string
	Model, Effort                       string
	Archived, Running, Draft            bool
	LastActivity, seen                  time.Time
}

type desktopRecordFile struct {
	HostID, EngineID, Title, Cwd string
	Model, Effort                string
	Archived, Draft              bool
	LastActivity                 time.Time
}

// send_message is never dispatched: the native tool delivers a peer envelope,
// not a user message, so catalog-only rows refuse Send instead.
var catalogTools = map[string]bool{
	"list_sessions": true, "get_session": true, "list_events": true, "set_session_title": true,
	"archive_session": true, "unarchive_session": true, "stop_session": true,
}

var catalogReadTools = map[string]bool{
	"list_sessions": true, "get_session": true, "list_events": true,
}

func catalogToolName(tool string) string { return desktopToolPrefix + tool }

func catalogStatus(entry catalogEntry) string {
	if entry.Archived {
		return "archived"
	}
	if entry.Running || entry.State == "running" || entry.State == "busy" {
		return "active"
	}
	return "idle"
}

func catalogRowChanged(old, value catalogEntry) bool {
	return old.Draft != value.Draft || old.Title != value.Title || old.Cwd != value.Cwd || old.EngineID != value.EngineID ||
		old.Model != value.Model || old.Effort != value.Effort ||
		old.Archived != value.Archived || old.Running != value.Running || old.State != value.State ||
		!old.LastActivity.Equal(value.LastActivity)
}

// desktopAnchorLocked selects the one desktop registration that carries the
// catalog slot: the newest by native activity, ties broken by native identity.
// A headless registration never carries the slot; the anchor must be a
// mounted Desktop session so catalog control stays with what the user sees.
func (a *Adapter) desktopAnchorLocked() *registration {
	var anchor *registration
	for id, r := range a.registrations {
		if r.origin != "desktop" || r.headless {
			continue
		}
		if anchor == nil || r.updated.After(anchor.updated) || r.updated.Equal(anchor.updated) && id < anchor.nativeID {
			anchor = r
		}
	}
	return anchor
}

// resolveLocked maps one requested identity onto its native owner. Registered
// sessions resolve through both the engine UUID and their catalog host identity;
// listing-only sessions resolve to their roster entry. The caller holds the lock.
func (a *Adapter) resolveLocked(id string) (string, *catalogEntry, error) {
	a.pruneLocked()
	if r := a.registrations[id]; r != nil {
		return r.nativeID, nil, nil
	}
	if a.origin == "desktop" && desktopHostID(id) {
		if engine, ok := a.hostToEngine[id]; ok && a.registrations[engine] != nil {
			return engine, nil, nil
		}
		if entry, ok := a.catalogLocked(id); ok {
			return "", &entry, nil
		}
	}
	return "", nil, protocol.ErrSessionGone
}

func (a *Adapter) resolveID(ctx context.Context, id string) (string, *catalogEntry, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.resolveLocked(id)
}

func (a *Adapter) catalogLocked(id string) (catalogEntry, bool) {
	for _, entry := range a.catalog {
		if entry.HostID == id {
			return entry, true
		}
	}
	return catalogEntry{}, false
}

func (a *Adapter) catalogCaps(archived, anchored bool) protocol.AdapterCapabilities {
	caps := protocol.AdapterCapabilities{History: true, LazyMessages: true,
		HistoryMode: "bounded", ActiveSend: "unsupported", Settings: []string{}}
	if !anchored {
		// A grace row outlives its anchor: history stays readable, control never is.
		return caps
	}
	if archived {
		caps.Archive = true // the native unarchive tool
		return caps
	}
	// No IdleSend: a dormant row has no user-message path; Send refuses it.
	caps.Stop, caps.Rename, caps.Archive = true, true, true
	return caps
}

func (a *Adapter) catalogAccessLocked(entry catalogEntry) (protocol.SessionAccess, error) {
	anchor := a.desktopAnchorLocked()
	nonce := a.catalogAnchor
	if nonce == "" {
		return protocol.SessionAccess{}, errors.New("Claude Desktop catalog anchor is unavailable")
	}
	anchored := anchor != nil && nonce == anchor.nonce
	return protocol.SessionAccess{NativeScopeID: a.scope,
		CanonicalSessionRef: a.canonical(entry.HostID, nonce), Binding: nonce,
		Capabilities: a.catalogCaps(entry.Archived, anchored)}, nil
}

// CatalogAccess is the row projection of the native catalog. A registered
// identity resolves through its live registration instead.
func (a *Adapter) CatalogAccess(ctx context.Context, id string) (protocol.SessionAccess, error) {
	if err := ctx.Err(); err != nil {
		return protocol.SessionAccess{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	engine, entry, err := a.resolveLocked(id)
	if err != nil {
		return protocol.SessionAccess{}, err
	}
	if engine != "" {
		return a.accessLocked(a.registrations[engine]), nil
	}
	return a.catalogAccessLocked(*entry)
}

// dispatchDesktopTool runs one whitelisted catalog tool through the anchor's
// own command slot. The command is delivered once; a lost or timed-out result
// is never replayed, and a mutation outcome stays unknown in that case.
func (a *Adapter) dispatchDesktopTool(ctx context.Context, hostID, tool, message, title string) (*desktopToolResult, error) {
	if err := protocol.ValidateScope(ctx); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !catalogTools[tool] {
		return nil, errors.New("Invalid Desktop catalog tool")
	}
	timeout := catalogMutationTimeout
	if catalogReadTools[tool] {
		timeout = catalogReadTimeout
	}
	command := modCommand{Operation: "desktop-tool", Tool: catalogToolName(tool)}
	if tool != "list_sessions" {
		if !desktopHostID(hostID) {
			return nil, errors.New("Invalid Desktop catalog session identity")
		}
		command.HostSessionID = hostID
	}
	switch tool {
	case "set_session_title":
		if !validDesktopRenameTitle(title) {
			return nil, errors.New("Invalid Desktop rename title")
		}
		command.Title = title
	default:
		if message != "" || title != "" {
			return nil, errors.New("Invalid Desktop catalog command")
		}
	}
	commandID, err := randomNonce()
	if err != nil {
		return nil, err
	}
	command.ID = commandID
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	a.mu.Lock()
	anchor := a.desktopAnchorLocked()
	if anchor == nil {
		a.mu.Unlock()
		return nil, errors.New("Claude Desktop catalog anchor is unavailable")
	}
	if binding := protocol.AccessBinding(ctx); binding != "" && binding != anchor.nonce {
		a.mu.Unlock()
		return nil, errors.New("Claude Desktop catalog access binding changed")
	}
	if anchor.catalog != nil {
		a.mu.Unlock()
		return nil, errors.New("Claude Desktop catalog control is busy")
	}
	pending := &pendingModCommand{command: command, ctx: ctx, changed: make(chan struct{}, 1)}
	anchor.catalog = pending
	nonce, key := anchor.nonce, anchor.nativeID
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		if r := a.registrations[key]; r != nil && r.nonce == nonce && r.catalog == pending {
			r.catalog = nil
		}
		a.mu.Unlock()
	}()
	for {
		a.mu.Lock()
		current, findErr := a.findLocked(key)
		if findErr != nil || current != anchor || current.nonce != nonce || current.catalog != pending {
			a.mu.Unlock()
			return nil, errDesktopToolUnconfirmed
		}
		result := pending.result
		a.mu.Unlock()
		if result != nil {
			if result.Tool == nil {
				return nil, errors.New("Invalid Desktop catalog result")
			}
			toolResult := *result.Tool
			switch toolResult.Status {
			case "matched", "applied":
				return &toolResult, nil
			case "timeout", "unknown":
				return &toolResult, errDesktopToolUnconfirmed
			case "refused":
				return &toolResult, errors.New("Claude Desktop catalog operation was refused")
			case "invalid":
				return &toolResult, errors.New("Claude Desktop catalog result was invalid: " + toolResult.Reason)
			case "busy":
				return &toolResult, errors.New("Claude Desktop catalog control is busy")
			default:
				return &toolResult, errors.New("Claude Desktop catalog tools are unavailable")
			}
		}
		select {
		case <-ctx.Done():
			return nil, errDesktopToolUnconfirmed
		case <-pending.changed:
		}
	}
}

func validDesktopToolReason(reason string) bool {
	switch reason {
	case "command-shape", "host-mismatch", "result-shape", "text-json", "text-too-large", "title-shape", "message-shape":
		return true
	}
	return false
}

// validateDesktopToolResult accepts only the exact outcome shape the catalog
// Mod can emit for this command, including the applied title readback.
func validateDesktopToolResult(p *pendingModCommand, result *modCommandResult) error {
	if result.Tool == nil || result.Rename != nil || result.Metadata != nil || result.Refusal != "" {
		return errors.New("Desktop catalog tool result required")
	}
	tool, command := result.Tool, p.command
	switch tool.Status {
	case "matched":
		if !result.OK || tool.Reason != "" || tool.Title != nil {
			return errors.New("Invalid Desktop catalog matched result")
		}
		switch command.Tool {
		case catalogToolName("list_sessions"), catalogToolName("get_session"), catalogToolName("list_events"):
			if len(tool.Text) > catalogToolTextMax || !utf8.ValidString(tool.Text) {
				return errors.New("Invalid Desktop catalog read text")
			}
			return nil
		case catalogToolName("stop_session"):
			if tool.Text != "" {
				return errors.New("Invalid Desktop catalog acknowledgement")
			}
			return nil
		}
		return errors.New("Invalid Desktop catalog matched result")
	case "applied":
		if !result.OK || tool.Reason != "" || tool.Text != "" {
			return errors.New("Invalid Desktop catalog applied result")
		}
		if command.Tool == catalogToolName("set_session_title") {
			if tool.Title == nil || *tool.Title != command.Title {
				return errors.New("Desktop catalog title readback changed")
			}
			return nil
		}
		if tool.Title == nil && (command.Tool == catalogToolName("archive_session") || command.Tool == catalogToolName("unarchive_session")) {
			return nil
		}
		return errors.New("Invalid Desktop catalog applied result")
	case "refused":
		if result.OK || tool.Reason != "" || tool.Text != "" || tool.Title != nil {
			return errors.New("Invalid Desktop catalog refusal")
		}
		return nil
	case "invalid":
		if result.OK || !validDesktopToolReason(tool.Reason) || tool.Text != "" || tool.Title != nil {
			return errors.New("Invalid Desktop catalog refusal reason")
		}
		return nil
	case "timeout", "unknown", "busy":
		if result.OK || tool.Reason != "" || tool.Text != "" || tool.Title != nil {
			return errors.New("Invalid Desktop catalog outcome")
		}
		return nil
	case "unavailable":
		if result.OK || tool.Text != "" || tool.Title != nil ||
			tool.Reason != "" && tool.Reason != "tool-missing" && tool.Reason != "native-failure" {
			return errors.New("Invalid Desktop catalog unavailability")
		}
		return nil
	}
	return errors.New("Invalid Desktop catalog result")
}

func (a *Adapter) updateCatalogEntry(hostID string, update func(*catalogEntry)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.catalog {
		if a.catalog[i].HostID == hostID {
			update(&a.catalog[i])
			return
		}
	}
}

func (a *Adapter) stopCatalog(ctx context.Context, hostID string) error {
	_, err := a.dispatchDesktopTool(ctx, hostID, "stop_session", "", "")
	if err == nil {
		a.changed(hostID)
	}
	return err
}

func (a *Adapter) renameCatalog(ctx context.Context, entry catalogEntry, title string) (protocol.Session, error) {
	if _, err := a.dispatchDesktopTool(ctx, entry.HostID, "set_session_title", "", title); err != nil {
		if errors.Is(err, errDesktopToolUnconfirmed) {
			return protocol.Session{}, errors.New("Claude native rename outcome unknown; request was not replayed")
		}
		return protocol.Session{}, err
	}
	a.updateCatalogEntry(entry.HostID, func(current *catalogEntry) { current.Title = title })
	a.changed(entry.HostID)
	access, err := a.CatalogAccess(ctx, entry.HostID)
	if err != nil {
		return protocol.Session{}, err
	}
	status := catalogStatus(entry)
	return protocol.Session{ID: entry.HostID, Title: protocol.Text(title), Cwd: entry.Cwd,
		UpdatedAt: float64(a.now().Unix()), Status: protocol.Known(&status), Access: &access}, nil
}

func (a *Adapter) archiveCatalog(ctx context.Context, entry catalogEntry, unarchive bool) (string, error) {
	tool := "archive_session"
	if unarchive {
		tool = "unarchive_session"
		if !entry.Archived {
			return "", errors.New("Claude Desktop session is not archived")
		}
	} else if entry.Archived {
		return "", errors.New("Claude Desktop session is already archived")
	}
	if _, err := a.dispatchDesktopTool(ctx, entry.HostID, tool, "", ""); err != nil {
		return "", err
	}
	a.updateCatalogEntry(entry.HostID, func(current *catalogEntry) { current.Archived = !unarchive })
	a.changed(entry.HostID)
	return entry.Cwd, nil
}

// readCatalog serves one listing-only row: the bounded native transcript is
// the whole page. Without a proven engine identity or a readable transcript
// the page stays empty instead of inventing rows.
func (a *Adapter) readCatalog(ctx context.Context, entry catalogEntry, cursor string, activity bool) (protocol.ConversationPage, error) {
	a.mu.Lock()
	access, err := a.catalogAccessLocked(entry)
	a.mu.Unlock()
	if err != nil {
		return protocol.ConversationPage{}, err
	}
	status := catalogStatus(entry)
	// The persisted record carries the native model and effort selection. Both
	// stay observation data: the catalog row never gains a settings write grant
	// from having a value to display.
	runtime := &protocol.Runtime{Status: status}
	if entry.Model != "" {
		model := entry.Model
		runtime.Model = &model
	}
	if entry.Effort != "" {
		effort := entry.Effort
		runtime.Effort = protocol.Known(&effort)
	}
	page := protocol.ConversationPage{Messages: []protocol.Message{}, Queued: []protocol.QueuedInput{},
		Access: &access, Runtime: runtime}
	if entry.EngineID == "" {
		if cursor != "" {
			return protocol.ConversationPage{}, errors.New("Claude Desktop catalog history is unavailable")
		}
		return page, nil
	}
	path := desktopTranscriptPath(ctx, entry.EngineID)
	if path == "" {
		if cursor != "" {
			return protocol.ConversationPage{}, errors.New("Claude Desktop catalog history is unavailable")
		}
		return page, nil
	}
	// The catalog window has no registration boundary of its own; every
	// persisted record qualifies and the constant binding spans all pages.
	snapshot := transcriptSnapshot{path: path, nonce: catalogHistoryNonce, origin: "desktop", registered: catalogCutoff}
	history, err := a.readTranscript(ctx, entry.EngineID, cursor, activity, snapshot)
	if err != nil {
		if cursor != "" {
			return protocol.ConversationPage{}, err
		}
		return page, nil
	}
	if cursor == "" && status != "active" && history.contextModel == entry.Model {
		runtime.ContextTokens = history.contextTokens
	}
	page.Messages = history.Messages
	page.NextCursor = history.NextCursor
	page.PageCursor = history.PageCursor
	return page, nil
}

// refreshCatalog keeps the roster bounded and fresh. A failed or busy listing
// retains the last observed rows while advancing the retry clock; rows retire
// on their own after the grace window once no anchor can confirm them.
func (a *Adapter) refreshCatalog(ctx context.Context) {
	if a.origin != "desktop" {
		return
	}
	a.mu.Lock()
	now := a.now()
	anchor := a.desktopAnchorLocked()
	var dropped []string
	if anchor == nil {
		kept := make([]catalogEntry, 0, len(a.catalog))
		for _, entry := range a.catalog {
			if now.Sub(entry.seen) > catalogGrace {
				dropped = append(dropped, entry.HostID)
				continue
			}
			kept = append(kept, entry)
		}
		a.catalog = kept
	}
	stale := a.catalogAt.IsZero() || now.Sub(a.catalogAt) >= catalogRefreshTTL
	if anchor != nil {
		stale = stale || a.catalogAnchor != anchor.nonce
	}
	if anchor == nil || !stale {
		a.mu.Unlock()
		for _, id := range dropped {
			a.changed(id)
		}
		return
	}
	a.mu.Unlock()
	for _, id := range dropped {
		a.changed(id)
	}
	// The active window can change while the bridge is fetching a list.
	if protocol.AccessBinding(ctx) == "" {
		ctx = protocol.WithAccessBinding(ctx, anchor.nonce)
	}
	listing, err := a.dispatchDesktopTool(ctx, "", "list_sessions", "", "")
	var records map[string]*desktopRecordFile
	var complete bool
	if err == nil {
		records, complete = a.scanDesktopRecords(ctx)
	}
	a.mu.Lock()
	if a.desktopAnchorLocked() != anchor {
		a.mu.Unlock()
		return
	}
	a.catalogAt = a.now()
	if err != nil {
		a.mu.Unlock()
		return
	}
	live, liveErr := parseCatalogSessions(listing.Text)
	if liveErr != nil {
		a.mu.Unlock()
		return
	}
	merged, changedIDs := a.mergeCatalogLocked(live, records, complete)
	a.catalog = merged
	a.catalogAnchor = anchor.nonce
	a.mu.Unlock()
	for _, id := range changedIDs {
		a.changed(id)
	}
}

func (a *Adapter) mergeCatalogLocked(live []catalogEntry, records map[string]*desktopRecordFile, complete bool) ([]catalogEntry, []string) {
	engineToHost, hostToEngine := a.engineToHost, a.hostToEngine
	if complete {
		engineToHost, hostToEngine = catalogMappings(records)
	}
	byHost := make(map[string]catalogEntry, len(live)+len(records))
	order := make([]string, 0, len(live)+len(records))
	now := a.now()
	for _, entry := range live {
		if _, ok := byHost[entry.HostID]; ok {
			continue
		}
		entry.seen = now
		byHost[entry.HostID] = entry
		order = append(order, entry.HostID)
	}
	if complete {
		hosts := make([]string, 0, len(records))
		for hostID := range records {
			hosts = append(hosts, hostID)
		}
		sort.Strings(hosts)
		for _, hostID := range hosts {
			record := records[hostID]
			entry, ok := byHost[hostID]
			if !ok {
				if len(order) >= maxCatalogRows {
					continue
				}
				entry = catalogEntry{HostID: hostID, Title: record.Title, Cwd: record.Cwd,
					Model: record.Model, Effort: record.Effort,
					Archived: record.Archived, LastActivity: record.LastActivity}
				order = append(order, hostID)
			} else {
				// The native listing never reports a selection; the record does.
				entry.Model, entry.Effort = record.Model, record.Effort
			}
			entry.Draft = record.Draft && (entry.State == "idle" || entry.State == "") && hostToEngine[hostID] == record.EngineID
			entry.seen = now
			byHost[hostID] = entry
		}
	}
	oldByHost := make(map[string]catalogEntry, len(a.catalog))
	for _, entry := range a.catalog {
		oldByHost[entry.HostID] = entry
	}
	merged := make([]catalogEntry, 0, len(order))
	changed := []string{}
	for _, hostID := range order {
		entry := byHost[hostID]
		if engine, ok := hostToEngine[hostID]; ok {
			entry.EngineID = engine
		}
		if old, ok := oldByHost[hostID]; ok && !catalogRowChanged(old, entry) {
			merged = append(merged, entry)
			continue
		}
		changed = append(changed, hostID)
		merged = append(merged, entry)
	}
	for hostID := range oldByHost {
		if _, ok := byHost[hostID]; !ok {
			changed = append(changed, hostID)
		}
	}
	a.engineToHost, a.hostToEngine = engineToHost, hostToEngine
	return merged, changed
}

func (a *Adapter) scanDesktopRecords(ctx context.Context) (map[string]*desktopRecordFile, bool) {
	found := make(map[string]*desktopRecordFile)
	conflicted := make(map[string]bool)
	complete := walkDesktopMetadata(ctx, func(path string) bool {
		record := parseDesktopRecordFile(path)
		if record == nil {
			return true
		}
		if prior := found[record.HostID]; prior != nil {
			// A host can occur under different account directories. Neither
			// file proves a unique route, even if the engine IDs agree.
			conflicted[prior.EngineID], conflicted[record.EngineID] = true, true
		} else {
			found[record.HostID] = record
		}
		// The metadata walker bounds identity checks at 1024 records. Only
		// the visible catalog is capped at maxCatalogRows.
		return true
	})
	for host, record := range found {
		if conflicted[record.EngineID] {
			delete(found, host)
		}
	}
	return found, complete
}

func parseDesktopRecordFile(path string) *desktopRecordFile {
	base := filepath.Base(path)
	if !strings.HasPrefix(base, "local_") {
		return nil
	}
	var record struct {
		Kind         string `json:"recordKind"`
		HostID       string `json:"sessionId"`
		EngineID     string `json:"cliSessionId"`
		Title        string `json:"title"`
		Cwd          string `json:"cwd"`
		Model        string `json:"model"`
		Effort       string `json:"effort"`
		Archived     bool   `json:"isArchived"`
		LastActivity int64  `json:"lastActivityAt"`
	}
	data := readTitleFile(path, 256<<10)
	if json.Unmarshal(data, &record) != nil || record.Kind != "" && record.Kind != "ccd" {
		return nil
	}
	if !desktopHostID(record.HostID) || !nativeUUID.MatchString(record.EngineID) || base != record.HostID+".json" {
		return nil
	}
	value := &desktopRecordFile{Draft: emptyDesktopRecord(data), HostID: record.HostID, EngineID: record.EngineID, Archived: record.Archived}
	if len(record.Title) <= 4096 && utf8.ValidString(record.Title) {
		value.Title = record.Title
	}
	if len(record.Cwd) <= 4096 {
		value.Cwd = record.Cwd
	}
	if validNativeModel(record.Model) {
		value.Model = record.Model
	}
	if validObservedEffort(record.Effort) {
		value.Effort = record.Effort
	}
	if record.LastActivity > 0 {
		value.LastActivity = time.UnixMilli(record.LastActivity)
	}
	return value
}

// catalogMappings keeps only unambiguous native associations. A shared engine
// identity or a host served by two files qualifies neither row.
func catalogMappings(records map[string]*desktopRecordFile) (map[string]string, map[string]string) {
	engines := make(map[string]int, len(records))
	for _, record := range records {
		engines[record.EngineID]++
	}
	engineToHost := make(map[string]string, len(records))
	hostToEngine := make(map[string]string, len(records))
	for hostID, record := range records {
		if engines[record.EngineID] != 1 {
			continue
		}
		engineToHost[record.EngineID], hostToEngine[hostID] = hostID, record.EngineID
	}
	return engineToHost, hostToEngine
}

func parseCatalogSessions(text string) ([]catalogEntry, error) {
	if len(text) > catalogToolTextMax {
		return nil, errors.New("Claude Desktop listing exceeds the read bound")
	}
	var rows []struct {
		SessionID    string `json:"sessionId"`
		Title        string `json:"title"`
		Cwd          string `json:"cwd"`
		Archived     bool   `json:"isArchived"`
		Running      bool   `json:"isRunning"`
		State        string `json:"state"`
		LastActivity string `json:"lastActivityAt"`
	}
	if json.Unmarshal([]byte(text), &rows) != nil {
		return nil, errors.New("Claude Desktop listing is not a native array")
	}
	entries := make([]catalogEntry, 0, min(len(rows), maxCatalogRows))
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		if seen[row.SessionID] || !desktopHostID(row.SessionID) || len(entries) >= maxCatalogRows {
			continue
		}
		seen[row.SessionID] = true
		entry := catalogEntry{HostID: row.SessionID, Title: row.Title, Cwd: row.Cwd,
			Archived: row.Archived, Running: row.Running}
		if len(entry.Title) > 4096 || !utf8.ValidString(entry.Title) {
			entry.Title = ""
		}
		if len(entry.Cwd) > 4096 {
			entry.Cwd = ""
		}
		if len(row.State) <= 64 {
			entry.State = row.State
		}
		if activity, err := time.Parse(time.RFC3339Nano, row.LastActivity); err == nil {
			entry.LastActivity = activity
		}
		entries = append(entries, entry)
	}
	return entries, nil
}
