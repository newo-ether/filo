package service

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/newo-ether/filo/internal/history"
	"github.com/newo-ether/filo/internal/protocol"
)

// An embedded TUI may have no daemon endpoint. Attribute its main thread by
// the native exclusive writer file held by that interactive process. This
// path is strictly observational, never a reason to resume or claim a turn.
type cliWriter struct {
	pid   uint32
	start uint64
	scope string
}
type cliWriterCatalog struct {
	owners func(context.Context) map[uint32]uint64
	mu     sync.RWMutex
	rows   map[string]cliWriter
}

func (w *cliWriterCatalog) clear() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rows = nil
}
func (w *cliWriterCatalog) record(id string) (cliWriter, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	r, ok := w.rows[id]
	return r, ok
}
func (w *cliWriterCatalog) admitted(id string) bool {
	_, ok := w.record(id)
	return ok
}
func (w cliWriter) access(id string) protocol.SessionAccess {
	a := codexReadIdentity(w.scope, id)
	a.Capabilities = snapshotCapabilities()
	a.Binding = providerIdentity("codex-cli-writer", a.Binding, strconv.FormatUint(uint64(w.pid), 10), strconv.FormatUint(w.start, 10))
	return a
}
func writerLock(home, id string) string {
	return filepath.Join(home, "thread-writer-locks", id+".lock")
}

// Identity comes from a live handle, never a timestamp or a transcript name.
// Do not follow linked lock directories or non-regular entries.
func observedLocks(ctx context.Context, home, scope string, owners map[uint32]uint64) map[string]cliWriter {
	if len(owners) == 0 || len(owners) > 128 || ctx.Err() != nil {
		return nil
	}
	dir := filepath.Join(home, "thread-writer-locks")
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer d.Close()
	names, err := d.Readdirnames(513)
	if err != nil && err != io.EOF || len(names) > 512 {
		return nil
	}
	candidates := map[string]cliWriter{}
	for _, name := range names {
		if ctx.Err() != nil {
			return nil
		}
		id, ok := strings.CutSuffix(name, ".lock")
		if !ok || !uuidPattern.MatchString(id) {
			continue
		}
		path := writerLock(home, id)
		file, err := os.Lstat(path)
		if err != nil || !file.Mode().IsRegular() {
			continue
		}
		owns := presenceProbe(path)
		for pid, start := range owners {
			if ctx.Err() != nil {
				return nil
			}
			if pid <= 4 || start == 0 || !owns(pid) {
				continue
			}
			if _, exists := candidates[id]; exists {
				delete(candidates, id)
				break
			}
			candidates[id] = cliWriter{pid, start, scope}
		}
	}
	return candidates
}
func (s *CLIControlledSessions) writerRows(ctx context.Context, seen map[string]bool) []protocol.Session {
	next := map[string]cliWriter{}
	defer func() {
		s.writers.mu.Lock()
		s.writers.rows = next
		s.writers.mu.Unlock()
	}()
	owners := s.writers.owners(ctx)
	if len(owners) == 0 {
		return nil
	}
	home, err := s.sharedFactory.home(ctx)
	if err != nil {
		return nil
	}
	scope, err := s.scope(ctx)
	if err != nil || scope == "" {
		return nil
	}
	locked := observedLocks(ctx, home, scope, owners)
	ids := make([]string, 0, len(locked))
	for id := range locked {
		ids = append(ids, id)
	}
	rows := history.TerminalRows(ctx, home, ids)
	count := map[uint32]int{}
	for _, row := range rows {
		count[locked[row.ID].pid]++
	}
	// A single terminal can leave an old main thread open during a switch.
	// Wait for a unique live main thread instead of choosing by recency.
	result := []protocol.Session{}
	for _, row := range rows {
		w := locked[row.ID]
		if seen[row.ID] || s.isShared(row.ID) || count[w.pid] != 1 || !holdsPresence(writerLock(home, row.ID), w.pid) {
			continue
		}
		if owned, e := s.factory.Owns(row.ID); e != nil || owned {
			continue
		}
		access := w.access(row.ID)
		row.Access = &access
		next[row.ID] = w
		result = append(result, row)
	}
	return result
}
func (s *CLIControlledSessions) writerAccess(ctx context.Context, id, scope string) (protocol.SessionAccess, error) {
	w, ok := s.writers.record(id)
	if !ok || w.scope != scope || s.sharedFactory == nil || s.writers.owners == nil || s.isShared(id) {
		return protocol.SessionAccess{}, protocol.ErrSessionGone
	}
	home, err := s.sharedFactory.home(ctx)
	owners := s.writers.owners(ctx)
	if err != nil || owners[w.pid] != w.start {
		return protocol.SessionAccess{}, protocol.ErrSessionGone
	}
	// Recheck both sides of the pairing. An old lock can remain open
	// while a TUI switches threads, or a second owner can acquire it.
	locks := observedLocks(ctx, home, scope, owners)
	if locks[id] != w {
		return protocol.SessionAccess{}, protocol.ErrSessionGone
	}
	ids := []string{}
	for active, holder := range locks {
		if holder == w {
			ids = append(ids, active)
		}
	}
	if rows := history.TerminalRows(ctx, home, ids); len(rows) != 1 || rows[0].ID != id || !holdsPresence(writerLock(home, id), w.pid) {
		return protocol.SessionAccess{}, protocol.ErrSessionGone
	}
	if r, ok := s.writers.record(id); !ok || r != w {
		return protocol.SessionAccess{}, taskAccessChanged()
	}
	return w.access(id), protocol.ValidateScope(ctx)
}
func (s *CLIControlledSessions) readWriter(ctx context.Context, id, cursor string, activity bool, excluded []string) (protocol.ConversationPage, error) {
	access, err := s.Access(ctx, id)
	if err != nil {
		return protocol.ConversationPage{}, err
	}
	binding := protocol.AccessBinding(ctx)
	if (binding != "" && binding != access.Binding) || access.Capabilities.IdleSend || !s.writers.admitted(id) {
		return protocol.ConversationPage{}, taskAccessChanged()
	}
	page, err := s.reader.Read(ctx, id, cursor, activity, excluded)
	if err != nil {
		return protocol.ConversationPage{}, err
	}
	if s.ValidateAccess(ctx, id, access.Binding) != nil || !s.writers.admitted(id) {
		return protocol.ConversationPage{}, taskAccessChanged()
	}
	page.Access = &access
	if page.Runtime != nil {
		page.Runtime.Question = nil
	}
	return page, nil
}
