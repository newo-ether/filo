package service

import "context"

// Status needs a current CLI owner. A process without an attached task, or a
// daemon holding only retired threads, stays disconnected.
func (s *CLIControlledSessions) Status(ctx context.Context) AdapterStatus {
	return s.nativeStatus(ctx, resolveCLIRuntime)
}

func (s *CLIControlledSessions) nativeStatus(ctx context.Context, runtime func() (string, error)) AdapterStatus {
	before, err := s.scope(ctx)
	if err != nil {
		return sourceStatus("unavailable", "native_scope_unavailable")
	}
	if _, err := runtime(); err != nil {
		return sourceStatus("unavailable", "native_runtime_unavailable")
	}
	s.mu.Lock()
	ids := make([]string, 0, len(s.entries))
	for id := range s.entries {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	connected := false
	for _, id := range ids {
		access, err := s.TaskSessions.Access(ctx, id)
		if err == nil && access.Capabilities.Live {
			connected = true
			break
		}
	}
	if !connected && s.sharedFactory != nil {
		probe := true
		if s.sharedFactory.tui != nil {
			// With the terminal liveness source wired, an online adapter needs
			// at least one live interactive process; loaded threads alone prove
			// nothing because they outlive their terminals.
			processes, err := s.sharedFactory.tui(ctx)
			probe = err == nil && len(processes) > 0
			if !probe && s.writers.owners != nil {
				probe = len(s.writers.owners(ctx)) > 0
			}
		}
		if probe {
			page, err := s.liveCatalog(ctx, "")
			connected = err == nil && len(page.Sessions) > 0
		}
	}
	after, err := s.scope(ctx)
	if err != nil || before != after {
		return sourceStatus("unavailable", "native_scope_unavailable")
	}
	if connected {
		return AdapterStatus{State: "connected"}
	}
	return sourceStatus("disconnected", "native_connection_unavailable")
}
