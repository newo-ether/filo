package service

import (
	"context"
	"errors"
	"net/url"

	"github.com/newo-ether/filo/internal/protocol"
)

// OpenCode v2 pages are requested newest first. A continuation already
// includes the ordering and cannot carry a second order parameter.
type openCodeProvider struct{ sessionAPI }

func openCode(_ string) snapshotProvider {
	return &openCodeProvider{&terminalService{localPool("opencode")}}
}
func openCodeDesktop(_ string) snapshotProvider {
	old := newLocalReader("opencode-desktop")
	if old.configured() {
		return &openCodeProvider{old}
	}
	return &openCodeProvider{newCodeService()}
}

type openCodePage[T any] struct {
	Data   []T
	Cursor *struct{ Next *string }
}
type openCodeSession struct {
	ID, ParentID, Title, Subpath string
	Time                         struct{ Updated, Busy, Idle, Archived int64 }
	Model                        codeModelRef
	Tokens                       *codeUsage
	Location                     struct{ Directory string }
}

func (s openCodeSession) directory() string {
	if s.Location.Directory != "" {
		return s.Location.Directory
	}
	return s.Subpath
}

func (p *openCodeProvider) Scope(ctx context.Context) (string, error) {
	return p.discover(ctx, func(ctx context.Context) error {
		var probe openCodePage[openCodeSession]
		if err := p.request(ctx, "session?limit=1", nil, &probe); err != nil {
			return err
		}
		if probe.Data == nil || probe.Cursor == nil {
			return sourceUnsupported()
		}
		return nil
	})
}
func openCodeQuery(cursor string) string {
	if cursor != "" {
		return "?cursor=" + url.QueryEscape(cursor)
	}
	return "?limit=50&order=desc"
}
func (p *openCodeProvider) Catalog(ctx context.Context, cursor string) (protocol.SessionPage, error) {
	var raw openCodePage[openCodeSession]
	var page protocol.SessionPage
	if err := p.request(ctx, "session"+openCodeQuery(cursor), nil, &raw); err != nil {
		return page, err
	}
	if raw.Data == nil || raw.Cursor == nil || len(raw.Data) > 50 {
		return page, sourceUnsupported()
	}
	page.NextCursor = raw.Cursor.Next
	page.Sessions = make([]protocol.Session, 0, len(raw.Data))
	parents := make(map[string]bool)
	for _, row := range raw.Data {
		if row.ParentID != "" {
			parents[row.ParentID] = true
		}
	}
	for _, row := range raw.Data {
		if !validSessionRef(row.ID) {
			return protocol.SessionPage{}, errors.New("Invalid OpenCode session")
		}
		if !parents[row.ID] && p.blankSession(ctx, row) {
			continue
		}
		if row.Title == "" {
			row.Title = row.ID
		}
		page.Sessions = append(page.Sessions, row.session())
		if row.Time.Busy > row.Time.Idle {
			status := "active"
			turn := row.activeTurn()
			page.Statuses = append(page.Statuses, protocol.SessionStatus{ID: row.ID, Status: &status, ActiveTurnID: &turn})
		}
	}
	return page, nil
}
func (p *openCodeProvider) Page(ctx context.Context, id, cursor string) (protocol.ConversationPage, error) {
	var raw openCodePage[openCodeMessage]
	var page protocol.ConversationPage
	if !validSessionRef(id) {
		return page, sourceUnsupported()
	}
	path := "session/" + url.PathEscape(id) + "/message"
	if err := p.request(ctx, path+openCodeQuery(cursor), nil, &raw); err != nil {
		return page, err
	}
	if raw.Data == nil || raw.Cursor == nil || len(raw.Data) > 50 {
		return page, sourceUnsupported()
	}
	page.NextCursor = raw.Cursor.Next
	// At a split pair, inspect only the next native page. If it is not
	// available, keep the visible failure and the original continuation.
	if n, next := len(raw.Data), page.NextCursor; n > 1 && raw.Data[n-1].failedIdle() &&
		next != nil && *next != "" && *next != cursor && len(*next) <= 16384 {
		var older openCodePage[openCodeMessage]
		if err := p.request(ctx, path+openCodeQuery(*next), nil, &older); err == nil &&
			older.Cursor != nil && len(older.Data) > 0 && len(older.Data) <= 50 && raw.Data[n-1].repeatsFailure(older.Data[0]) {
			raw.Data = raw.Data[:n-1]
		}
	}
	if err := projectOpenCode(&page, raw.Data); err != nil {
		return protocol.ConversationPage{}, err
	}
	if p.native() {
		s, err := p.session(ctx, id)
		if err != nil {
			return protocol.ConversationPage{}, err
		}
		page.ImageRoot = s.Location.Directory
		if cursor != "" {
			return page, nil
		}
		if err := p.live(ctx, &page, s, raw.Data); err != nil {
			return protocol.ConversationPage{}, err
		}
		p.contextMeter(ctx, s, raw.Data).apply(page.Runtime)
	}
	return page, nil
}
