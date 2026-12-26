package codex

import "github.com/newo-ether/filo/internal/protocol"

// StartTurn starts one turn with the service tier confirmed on this native
// attachment. The native turn API defaults an omitted tier rather than retaining
// the thread setting, so a known value must accompany every new turn.
func (s *NativeTaskSession) StartTurn(threadID string, input []any, clientID string) (any, error) {
	s.mu.Lock()
	mode := s.pendingPermissions[threadID]
	delete(s.pendingPermissions, threadID)
	s.mu.Unlock()
	return s.StartConfiguredTurn(threadID, input, clientID, protocol.SessionSettings{}, mode)
}

func (s *NativeTaskSession) StartConfiguredTurn(threadID string, input []any, clientID string, draft protocol.SessionSettings, mode string) (any, error) {
	params := map[string]any{"threadId": threadID, "input": input, "clientUserMessageId": clientID}
	s.mu.Lock()
	tier := s.settings[threadID].ServiceTier
	s.mu.Unlock()
	if tier.Known {
		params["serviceTier"] = tier.Value
	}
	if mode != "" {
		for key, value := range PermissionPreset(mode) {
			params[key] = value
		}
	}
	if draft.Model.Known {
		params["model"] = draft.Model.Value
	}
	if draft.Effort.Known {
		params["effort"] = draft.Effort.Value
	}
	if draft.ServiceTier.Known {
		params["serviceTier"] = draft.ServiceTier.Value
	}
	return s.rpc.Request("turn/start", params)
}
