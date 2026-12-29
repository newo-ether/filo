package service

import (
	"context"
	"strconv"

	"github.com/newo-ether/filo/internal/protocol"
)

// Use only live metadata when observing children and background turns. A
// missing owner returns an unknown status, never an invented completion.
func (s *providerSurface) Statuses(ctx context.Context, ids []string) ([]protocol.SessionStatus, error) {
	p, ok := s.snapshotProvider.(StatusSource)
	scope := cachedSourceReadScope(ctx)
	if !ok || !s.caps.Live || len(ids) == 0 || len(ids) > 12 || scope == "" {
		return nil, sourceUnsupported()
	}
	current, err := p.Statuses(protocol.WithNativeScopeID(ctx, scope), ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]protocol.SessionStatus, len(current))
	for _, item := range current {
		if _, duplicate := byID[item.ID]; duplicate {
			return nil, sourceAccessChanged()
		}
		byID[item.ID] = item
	}
	rows := make([]protocol.SessionStatus, len(ids))
	for i, id := range ids {
		rows[i] = byID[id]
		rows[i].ID = id
	}
	return rows, nil
}

func (p *agoraProvider) Statuses(ctx context.Context, ids []string) ([]protocol.SessionStatus, error) {
	var result statusesResponse
	_, err := p.call(ctx, map[string]any{"op": "statuses", "ids": ids}, &result)
	return result.Statuses, err
}

func nativeStatus(id string, active bool) protocol.SessionStatus {
	status := "idle"
	if active {
		status = "active"
	}
	return protocol.SessionStatus{ID: id, Status: &status}
}

func (r openCodeSession) status() protocol.SessionStatus {
	turn := r.activeTurn()
	v := nativeStatus(r.ID, turn != "")
	if turn != "" {
		v.ActiveTurnID = &turn
	}
	return v
}

func (p *openCodeProvider) Statuses(ctx context.Context, ids []string) ([]protocol.SessionStatus, error) {
	var rows []protocol.SessionStatus
	for _, id := range ids {
		r, err := p.session(ctx, id)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		v := r.status()
		if v.ActiveTurnID != nil {
			if request, err := p.pending(ctx, r, *v.ActiveTurnID, []openCodeMessage{}); err == nil && request != nil {
				v.RequestID, v.Approval = request.question.ID, request.question.Approval != ""
			}
		} else if r.Time.Busy > 0 {
			completed := providerIdentity(id, strconv.FormatInt(r.Time.Busy, 10))
			v.CompletedTurnID = &completed
		}
		rows = append(rows, v)
	}
	return rows, nil
}

func (r harnessSession) status() protocol.SessionStatus {
	v := nativeStatus(r.SessionID, r.Running)
	if r.Running && r.Question != nil {
		v.RequestID, v.Approval = r.Question.ID, r.Question.Approval
	}
	return v
}

func (p *harnessProvider) Statuses(ctx context.Context, ids []string) ([]protocol.SessionStatus, error) {
	live, err := p.rows(ctx)
	if err != nil {
		return nil, err
	}
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	var rows []protocol.SessionStatus
	for _, r := range live {
		if !wanted[r.SessionID] {
			continue
		}
		rows = append(rows, r.status())
	}
	return rows, nil
}

func (p *gravityProvider) Statuses(ctx context.Context, ids []string) ([]protocol.SessionStatus, error) {
	d, err := p.directory(ctx)
	if err != nil {
		return nil, err
	}
	var rows []protocol.SessionStatus
	for _, id := range ids {
		r, ok := d.rows[id]
		if !ok {
			continue
		}
		v, err := r.liveStatus(ctx)
		if err != nil {
			return nil, err
		}
		rows = append(rows, v)
	}
	return rows, nil
}
