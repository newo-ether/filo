package service

import (
	"context"
	"slices"

	"github.com/newo-ether/filo/internal/protocol"
)

// Admission comes from the terminal that owned the row at discovery time.
// A surviving daemon, a saved thread and a new process reusing the PID all
// lack that authority. A fresh List can admit a new terminal for the same ID.
func (f *cliSharedFactory) live(ctx context.Context, id string) bool {
	record, ok := f.record(id)
	if !ok || ctx.Err() != nil {
		return false
	}
	if f.daemon == nil {
		return cliSharedLease(ctx, record)
	}
	if f.tui == nil {
		return true
	}
	processes, err := f.tui(ctx)
	if err != nil || ctx.Err() != nil {
		return false
	}
	for _, process := range processes {
		if sameCLITerminal(record.terminal, process) {
			f.mu.Lock()
			observed, current := f.observed, f.tasks[id]
			f.mu.Unlock()
			return current == record && observed.unchanged(ctx, process)
		}
	}
	f.mu.Lock()
	if f.tasks[id] == record {
		delete(f.tasks, id)
	}
	f.mu.Unlock()
	return false
}

func sameCLITerminal(a, b cliTUIProcess) bool {
	return a.PID > 0 && a.PID == b.PID && a.selection == b.selection && !a.Created.IsZero() && a.Created.Equal(b.Created) &&
		cliTUIDirectoryKey(a.Cwd) == cliTUIDirectoryKey(b.Cwd)
}

func (s *CLIControlledSessions) terminalMatches(id string, entry *taskSessionsEntry) bool {
	record, ok := s.sharedFactory.record(id)
	if !ok || entry == nil {
		return false
	}
	if s.sharedFactory.daemon != nil && s.sharedFactory.tui == nil {
		return true // direct daemon transport without a terminal registry
	}
	switch c := entry.connection.(type) {
	case *daemonConnection:
		return sameCLITerminal(c.record.terminal, record.terminal)
	case *cliSharedConnection:
		return c.record == record
	}
	return false
}

func (s *CLIControlledSessions) sameTerminal(id string) bool {
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	return s.terminalMatches(id, s.shared.entries[id])
}

// Reading through the generic TaskSessions fallback without a current entry
// would reopen a historical page. Keep the exact owner across each read.
func (s *CLIControlledSessions) liveEntry(ctx context.Context, id string) (*TaskSessions, *taskSessionsEntry, error) {
	target := s.TaskSessions
	if s.isShared(id) {
		target = s.shared
	}
	target.mu.Lock()
	entry := target.entries[id]
	target.mu.Unlock()
	if entry == nil {
		return nil, nil, protocol.ErrSessionGone
	}
	if _, err := s.Access(ctx, id); err != nil {
		return nil, nil, err
	}
	if (target == s.shared) != s.isShared(id) {
		return nil, nil, taskAccessChanged()
	}
	return target, entry, nil
}

func (s *TaskSessions) sameEntry(id string, entry *taskSessionsEntry) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.draining && s.entries[id] == entry
}

// A TUI can issue /new without changing its PID. Check the bounded identity
// list on our existing connection; only changes require a fresh pairing.
// Avoid reading the turns or opening a new connection for every poll.
func (s *CLIControlledSessions) selectedTerminal(ctx context.Context, id string) bool {
	f := s.sharedFactory
	if !f.live(ctx, id) {
		return false
	}
	if f.tui == nil || f.daemon == nil {
		return true
	}
	s.shared.mu.Lock()
	entry := s.shared.entries[id]
	s.shared.mu.Unlock()
	if entry == nil {
		return false
	}
	connection, ok := entry.connection.(*daemonConnection)
	if !ok {
		return false
	}
	ids, err := readLoadedIDs(ctx, connection.host, 8)
	if err != nil {
		return false
	}
	f.mu.Lock()
	same := slices.Equal(ids, f.loaded)
	f.mu.Unlock()
	if !same {
		s.catalogMu.Lock()
		_, err = f.catalog(ctx)
		s.pruneSharedEntries()
		s.catalogMu.Unlock()
		if err != nil {
			return false
		}
	}
	return s.shared.sameEntry(id, entry) && s.sameTerminal(id)
}

// Recheck the exact connection at dispatch, without refreshing or reattaching
// while a mutation holds entry.operation. A changed roster needs fresh admission.
func (s *CLIControlledSessions) stillSelected(ctx context.Context, id string, entry *taskSessionsEntry) bool {
	if !s.shared.sameEntry(id, entry) || !s.sameTerminal(id) {
		return false
	}
	f := s.sharedFactory
	if c, ok := entry.connection.(*daemonConnection); ok && f.tui != nil {
		ids, err := readLoadedIDs(ctx, c.host, 8)
		if err != nil {
			return false
		}
		f.mu.Lock()
		same := slices.Equal(ids, f.loaded)
		f.mu.Unlock()
		if !same {
			return false
		}
	}
	return f.live(ctx, id) && s.shared.sameEntry(id, entry) && s.sameTerminal(id)
}
