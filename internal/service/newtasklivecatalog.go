package service

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/newo-ether/filo/internal/history"
	"github.com/newo-ether/filo/internal/protocol"
)

// A rejected resume must not prevent read-only paging. Mutations still return
// the original conflict. Never release a lock or retry a failed send here.
func nativeWriterConflict(err error) bool {
	return err != nil && strings.Contains(err.Error(), "already has an active writer")
}

// liveThreadMetadata is the optional live catalog of one native connection. A
// connection that cannot read live threads (an auxiliary pipe bridge or a CLI
// adapter) does not implement it, and the persisted catalog stays authoritative.
type liveThreadMetadata interface {
	LoadedThreads() ([]protocol.Session, error)
	ThreadRuntime(id string) (*protocol.Runtime, error)
}

// List reads the read-only native catalog and adds the threads the native host
// still holds in memory. Listing never opens a connection.
func (s *TaskSessions) List(ctx context.Context, cursor string) (protocol.SessionPage, error) {
	page, err := s.history.List(ctx, cursor)
	if err != nil {
		return page, err
	}
	if cursor != "" {
		// A live row belongs to the first page only: it is not part of the
		// persisted keyset, so a later page cannot refer to it.
		return page, nil
	}
	live, ok := s.metadata.(liveThreadMetadata)
	if !ok {
		return page, nil
	}
	loaded, err := live.LoadedThreads()
	if err != nil || len(loaded) == 0 {
		// The persisted catalog stays authoritative. A live read that fails must
		// never hide a task that is already on disk.
		return page, nil
	}
	return mergeLoadedSessions(page, loaded), nil
}

// heldTaskPage keeps a thread the native host still holds whose rollout is not
// written yet. It has no persisted history, but it is a real task, and reporting
// it as missing would hide the conversation the user just opened.
func (s *TaskSessions) heldTaskPage(id, cursor string, readErr error) (protocol.ConversationPage, error) {
	var pending *history.NativeTaskNotIndexed
	if cursor != "" || !errors.As(readErr, &pending) || pending.TaskID != id {
		return protocol.ConversationPage{}, readErr
	}
	live, ok := s.metadata.(liveThreadMetadata)
	if !ok {
		return protocol.ConversationPage{}, readErr
	}
	runtime, err := live.ThreadRuntime(id)
	if err != nil || runtime.Status == "notLoaded" {
		return protocol.ConversationPage{}, readErr
	}
	return protocol.ConversationPage{Messages: []protocol.Message{}, Queued: []protocol.QueuedInput{},
		Runtime: runtime}, nil
}

// mergeLoadedSessions adds the loaded threads the catalog has not published yet
// and refreshes the status of a loaded thread the catalog already lists. A live
// thread can be newer than every persisted row, because it accepted a message
// before its rollout was written, so the union keeps the catalog's own descending
// order instead of prepending.
func mergeLoadedSessions(page protocol.SessionPage, loaded []protocol.Session) protocol.SessionPage {
	// Only a thread newer than the last persisted row can join this page: the next
	// page is a keyset below that row, so a live row beyond it would be listed
	// twice. A page without a next cursor has reached the end of the catalog.
	var boundary *protocol.Session
	if page.NextCursor != nil && len(page.Sessions) > 0 {
		last := page.Sessions[len(page.Sessions)-1]
		boundary = &last
	}
	at := make(map[string]int, len(page.Sessions))
	for index, row := range page.Sessions {
		at[row.ID] = index
	}
	missing := make([]protocol.Session, 0, len(loaded))
	for _, row := range loaded {
		index, listed := at[row.ID]
		if !listed {
			if boundary == nil || newerThan(row, *boundary) {
				missing = append(missing, row)
			}
			continue
		}
		current := page.Sessions[index]
		current.Status = row.Status
		current.Draft = current.Draft && row.Draft
		if current.Title == "" {
			current.Title = row.Title
		}
		if current.Cwd == "" {
			current.Cwd = row.Cwd
		}
		page.Sessions[index] = current
	}
	rows := make([]protocol.Session, 0, len(page.Sessions)+len(missing))
	rows = append(rows, page.Sessions...)
	rows = append(rows, missing...)
	sort.Slice(rows, func(i, j int) bool { return newerThan(rows[i], rows[j]) })
	page.Sessions = rows
	return page
}

// newerThan reproduces the catalog order: the most recently updated task first,
// with the native identity breaking a tie.
func newerThan(row, other protocol.Session) bool {
	if row.UpdatedAt == other.UpdatedAt {
		return row.ID > other.ID
	}
	return row.UpdatedAt > other.UpdatedAt
}
