package service

import (
	"context"
	"errors"
	"slices"

	"github.com/newo-ether/filo/internal/protocol"
)

// Prefer a live roster over paged history. The fallback reads only catalog metadata and
// bounded status batches. It never calls Read, Attach, Models or a control operation.
type interactionReader interface {
	readInteractions(context.Context) ([]protocol.SessionStatus, error)
}

func interactionStatuses(ctx context.Context, s SessionAPI) ([]protocol.SessionStatus, error) {
	if reader, ok := s.(interactionReader); ok {
		return reader.readInteractions(ctx)
	}
	source, _ := s.(StatusSource)
	return pagedInteractions(ctx, s.List, source)
}

type interactionCatalog func(context.Context, string) (protocol.SessionPage, error)

func pagedInteractions(ctx context.Context, list interactionCatalog, source StatusSource) ([]protocol.SessionStatus, error) {
	var rows []protocol.SessionStatus
	cursor := ""
	seen := make(map[string]bool)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if seen[cursor] || len(seen) >= 32 {
			return rows, errIncompleteAlerts
		}
		seen[cursor] = true
		page, err := list(ctx, cursor)
		if err != nil {
			if cursor != "" {
				return rows, errIncompleteAlerts
			}
			return nil, err
		}
		batch, err := catalogInteractions(ctx, page, source)
		if err != nil {
			return nil, err
		}
		rows = append(rows, batch...)
		if page.NextCursor == nil || *page.NextCursor == "" {
			return rows, nil
		}
		if len(rows) >= maxPendingAlerts {
			return rows, errIncompleteAlerts
		}
		cursor = *page.NextCursor
	}
}

var errIncompleteAlerts = errors.New("partial interaction roster")

func catalogInteractions(ctx context.Context, page protocol.SessionPage, source StatusSource) ([]protocol.SessionStatus, error) {
	status := make(map[string]protocol.SessionStatus)
	for _, v := range page.Statuses {
		if _, duplicate := status[v.ID]; duplicate {
			return nil, sourceAccessChanged()
		}
		status[v.ID] = v
	}
	var result []protocol.SessionStatus
	var ids []string
	seen := map[string]bool{}
	for _, row := range page.Sessions {
		if !validSessionRef(row.ID) || seen[row.ID] {
			return nil, sourceAccessChanged()
		}
		seen[row.ID] = true
		if row.Access != nil && !row.Access.Capabilities.Live {
			continue
		}
		current := status[row.ID]
		if current.RequestID != "" {
			result = append(result, current)
			continue
		}
		if source == nil {
			continue
		}
		// Some terminal brokers report a waiting prompt without an active turn id.
		live := row.Access != nil && row.Access.Capabilities.Live
		if current.Status != nil || current.ActiveTurnID != nil {
			live = current.ActiveTurnID != nil || current.Status != nil && *current.Status == "active"
		} else if row.Status.Value != nil && *row.Status.Value == "active" {
			live = true
		}
		if live {
			ids = append(ids, row.ID)
		}
	}
	for batch := range slices.Chunk(ids, 12) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rows, err := source.Statuses(ctx, batch)
		if err != nil {
			return nil, err
		}
		for _, v := range rows {
			if !slices.Contains(batch, v.ID) {
				return nil, sourceAccessChanged()
			}
			if v.RequestID != "" {
				result = append(result, v)
			}
		}
	}
	return result, nil
}

func (s *providerSurface) readInteractions(ctx context.Context) ([]protocol.SessionStatus, error) {
	scope := cachedSourceReadScope(ctx)
	if scope == "" || !s.caps.Live {
		return nil, sourceAccessChanged()
	}
	ctx = protocol.WithNativeScopeID(ctx, scope)
	if reader, ok := s.snapshotProvider.(interactionReader); ok {
		return reader.readInteractions(ctx)
	}
	// Use the native roster before synthetic catalog grants. In particular an OpenCode
	// history row with no busy marker must never trigger a per-session lookup.
	source, _ := s.snapshotProvider.(StatusSource)
	return pagedInteractions(ctx, s.Catalog, source)
}

// Native prompts can have no active turn or belong to an older conversation. Newer
// Agora owners expose them alongside the identity probe, without a catalog scan.
func (p *agoraProvider) readInteractions(ctx context.Context) ([]protocol.SessionStatus, error) {
	var response struct {
		Version  int
		Statuses []protocol.SessionStatus
	}
	if _, err := p.call(ctx, map[string]any{"op": "info", "includeInteractions": true}, &response); err != nil {
		return nil, err
	}
	if response.Version != 1 {
		return nil, sourceUnsupported()
	}
	if response.Statuses == nil {
		return pagedInteractions(ctx, p.Catalog, nil)
	}
	return response.Statuses, nil
}

func (p *harnessProvider) readInteractions(ctx context.Context) ([]protocol.SessionStatus, error) {
	rows, err := p.rows(ctx)
	if err != nil {
		return nil, err
	}
	var result []protocol.SessionStatus
	for _, r := range rows {
		if r.Running && r.Question != nil {
			result = append(result, protocol.SessionStatus{ID: r.SessionID, RequestID: r.Question.ID, Approval: r.Question.Approval})
		}
	}
	return result, nil
}

func (p *gravityProvider) readInteractions(ctx context.Context) ([]protocol.SessionStatus, error) {
	d, err := p.directory(ctx)
	if err != nil {
		return nil, err
	}
	var result []protocol.SessionStatus
	for _, r := range d.rows {
		if r.observer != nil || !r.active() || r.StepCount == 0 {
			continue
		}
		steps, err := r.steps(ctx, max(0, r.StepCount-16), r.StepCount)
		if err != nil {
			return nil, err
		}
		if q, _ := r.pending(steps); q != nil {
			result = append(result, protocol.SessionStatus{ID: r.id, RequestID: q.ID, Approval: q.Approval != ""})
		}
	}
	return result, nil
}

// Only already loaded native threads and admitted keepers may have an interaction.
// No access lookup may resume a historical writer just to poll for notifications.
func (s *privateTaskSource) readInteractions(ctx context.Context) ([]protocol.SessionStatus, error) {
	ids := map[string]bool{}
	s.mu.Lock()
	for id := range s.entries {
		ids[id] = true
	}
	s.mu.Unlock()
	if live, ok := s.metadata.(liveThreadMetadata); ok {
		loaded, err := live.LoadedThreads()
		if err != nil && len(ids) == 0 {
			return nil, err
		}
		for _, row := range loaded {
			if row.Status.Value != nil && *row.Status.Value == "active" {
				ids[row.ID] = true
			}
		}
	}
	var result []protocol.SessionStatus
	for id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entry, err := s.acquire(ctx, id, false)
		if err != nil || entry == nil {
			continue
		}
		snapshot, err := entry.sessions.Snapshot(id)
		if err != nil || !s.sameEntry(id, entry) {
			continue
		}
		v := statusFromRuntime(protocol.SessionStatus{ID: id}, snapshot.Page.Runtime)
		if v.RequestID != "" {
			result = append(result, v)
		}
	}
	return result, nil
}
