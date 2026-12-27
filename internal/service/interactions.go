package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

// The alert feed is deliberately not a control surface. Never send prompt text, arguments,
// titles, file names, answers, grants or native request handles in the background.
type pendingAlert struct {
	Session  string `json:"sessionId"`
	Event    string `json:"eventId"`
	Approval bool   `json:"approval,omitempty"`
}

type interactionSource struct {
	ID      string         `json:"id"`
	Scope   string         `json:"nativeScopeId,omitempty"`
	Partial bool           `json:"partial,omitempty"`
	Pending []pendingAlert `json:"pending"`
}

type interactionSnapshot struct {
	Sources []interactionSource `json:"sources"`
}

func unavailableInteractions(id string, partial bool) interactionSource {
	return interactionSource{ID: id, Partial: partial, Pending: []pendingAlert{}}
}

// One slow native host must neither delay all other notifications indefinitely nor accumulate
// additional readers across polls. A partial response cannot acknowledge earlier requests.
func (s *Server) interactions(w *tracking, r *http.Request) error {
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	results := make(chan interactionSource, len(s.adapterOrder))
	sources := make([]interactionSource, 0, len(s.adapterOrder))
	index := make(map[string]int)
	for _, id := range s.adapterOrder {
		a := s.adapters[id]
		if !a.Capabilities.Live || !a.Capabilities.History {
			continue
		}
		index[id] = len(sources)
		sources = append(sources, unavailableInteractions(id, true))
		go func() {
			if !a.monitoring.CompareAndSwap(false, true) {
				results <- unavailableInteractions(a.ID, true)
				return
			}
			alerts := a.pendingAlerts(ctx)
			a.monitoring.Store(false)
			results <- alerts
		}()
	}
	for range sources {
		select {
		case v := <-results:
			sources[index[v.ID]] = v
		case <-ctx.Done():
			return s.respond(w, http.StatusOK, interactionSnapshot{Sources: sources})
		}
	}
	return s.respond(w, http.StatusOK, interactionSnapshot{Sources: sources})
}

func (a *adapterSurface) pendingAlerts(ctx context.Context) interactionSource {
	// Gateway descriptors are captured per source for this read only. The private endpoint
	// performs its own fresh identity checks on both sides of the actual native read.
	ctx = withSourceInfoSnapshot(ctx, false)
	v, err := a.view(ctx)
	if err != nil {
		return unavailableInteractions(a.ID, !errors.Is(err, protocol.ErrSessionGone))
	}
	if !v.Capabilities.History || !v.Capabilities.Live {
		return unavailableInteractions(a.ID, false)
	}
	if proxy, ok := v.Sessions.(interface {
		privateAlerts(context.Context, string) (interactionSource, error)
	}); ok {
		result, err := proxy.privateAlerts(ctx, v.scope)
		if err != nil || result.ID != a.ID {
			return unavailableInteractions(a.ID, true)
		}
		return result
	}
	return v.nativeAlerts(ctx)
}

func (source *userSource) privateAlerts(ctx context.Context, scope string) (interactionSource, error) {
	var result interactionSource
	body, err := source.worker.call(ctx, source.path("interactions"), nil)
	if err != nil {
		return result, err
	}
	if json.Unmarshal(body, &result) != nil || result.ID != source.id || result.Scope != scope ||
		result.Pending == nil || len(result.Pending) > maxPendingAlerts {
		return interactionSource{}, sourceAccessChanged()
	}
	seen := map[string]bool{}
	for _, item := range result.Pending {
		if !validSessionRef(item.Session) || !opaquePattern.MatchString(item.Event) || seen[item.Session] {
			return interactionSource{}, sourceAccessChanged()
		}
		seen[item.Session] = true
	}
	return result, nil
}

const maxPendingAlerts = 256

func (v *adapterView) nativeAlerts(ctx context.Context) interactionSource {
	result := unavailableInteractions(v.ID, false)
	result.Scope = v.scope
	if !v.Capabilities.Live || !v.Capabilities.History {
		return result
	}
	ctx = withSourceReadScope(ctx, v.scope)
	rows, err := interactionStatuses(ctx, v.Sessions)
	result.Partial = errors.Is(err, errIncompleteAlerts)
	if (err != nil && !result.Partial) || v.check(ctx) != nil {
		return unavailableInteractions(v.ID, true)
	}
	seen := map[string]bool{}
	for _, s := range rows {
		if !validSessionRef(s.ID) || s.RequestID == "" || seen[s.ID] {
			continue
		}
		if len(result.Pending) == maxPendingAlerts {
			result.Partial = true
			break
		}
		seen[s.ID] = true
		// Request identities persist for deferred questions even if a turn has ended.
		identity := s.RequestID
		if s.NoticeRef != "" {
			identity = "item/" + s.NoticeRef
		}
		event := providerIdentity(v.ID, v.scope, s.ID, identity)
		result.Pending = append(result.Pending, pendingAlert{Session: s.ID, Event: event, Approval: s.Approval})
	}
	return result
}
