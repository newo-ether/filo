package service

import (
	"context"
	"errors"

	"github.com/newo-ether/filo/internal/protocol"
)

// Statuses never allocates a writer. Persisted terminal identity remains useful
// even when the live native status is unknown after executor retirement.
func (s *TaskSessions) Statuses(ctx context.Context, ids []string) ([]protocol.SessionStatus, error) {
	if len(ids) > taskSessionsListedBound {
		return nil, errors.New("At most 30 listed sessions")
	}
	statuses := make([]protocol.SessionStatus, 0, len(ids))
	for _, id := range ids {
		statuses = append(statuses, s.status(ctx, id))
	}
	return statuses, nil
}

func (s *TaskSessions) status(ctx context.Context, id string) protocol.SessionStatus {
	result := protocol.SessionStatus{ID: id}
	entry, err := s.acquire(ctx, id, false)
	if err != nil {
		return result
	}
	if entry != nil {
		snapshot, err := entry.sessions.Snapshot(id)
		if err != nil {
			return result
		}
		return statusFromRuntime(result, snapshot.Page.Runtime)
	}
	// A thread the native host holds in memory has a live owner, so its status
	// wins over persisted evidence. A thread it does not hold answers notLoaded,
	// which is not a live status, and the rollout stays the only evidence.
	if live, ok := s.metadata.(liveThreadMetadata); ok {
		if runtime, err := live.ThreadRuntime(id); err == nil {
			if listed := listedStatus(runtime.Status); listed != nil {
				return statusFromRuntime(result, runtime)
			}
		}
	}
	page, err := s.history.Read(ctx, id, "", false, nil)
	if err != nil {
		return result
	}
	return statusFromRuntime(result, page.Runtime)
}

// statusFromRuntime projects one runtime as a listed status. A status the
// catalog does not publish stays unknown instead of being invented.
func statusFromRuntime(result protocol.SessionStatus, runtime *protocol.Runtime) protocol.SessionStatus {
	if runtime == nil {
		return result
	}
	result.Status = listedStatus(runtime.Status)
	result.ActiveTurnID = runtime.ActiveTurnID
	if q := runtime.Question; q != nil && ((q.Async && q.Approval == "") || (runtime.ActiveTurnID != nil && q.TurnID == *runtime.ActiveTurnID)) {
		result.RequestID = q.ID
		result.NoticeRef = q.NoticeRef
		result.Approval = q.Approval != ""
	}
	if runtime.CompletedTurnID.Known {
		result.CompletedTurnID = runtime.CompletedTurnID.Value
	}
	return result
}

func listedStatus(status string) *string {
	switch status {
	case "active", "idle", "ready":
		return &status
	}
	return nil
}

// mergeTaskMetadata supplements telemetry missing on a freshly attached native
// connection. Current native status and settings always take precedence.
func mergeTaskMetadata(page *protocol.ConversationPage, live protocol.ConversationPage) {
	persisted := page.Runtime
	page.Runtime = live.Runtime
	page.InputReceipts = protocol.MergeInputReceipts(page.InputReceipts, live.InputReceipts)
	if page.Runtime == nil || persisted == nil {
		return
	}
	current := *page.Runtime
	if persisted.Title != nil {
		current.Title = persisted.Title
	}
	if current.ContextTokens == nil {
		current.ContextTokens = persisted.ContextTokens
	}
	if current.ContextWindow == nil {
		current.ContextWindow = persisted.ContextWindow
	}
	if !current.ServiceTier.Known && persisted.ServiceTier.Known {
		current.ServiceTier = persisted.ServiceTier
		current.ServiceTierKnown = protocol.Known(true)
	}
	if !current.Effort.Known && persisted.Effort.Known {
		current.Effort = persisted.Effort
	}
	if !current.CompletedTurnID.Known && persisted.CompletedTurnID.Known {
		current.CompletedTurnID = persisted.CompletedTurnID
	}
	page.Runtime = &current
}
