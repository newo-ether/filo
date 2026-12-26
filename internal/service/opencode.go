package service

import (
	"context"
	"errors"
	"math"
	"net/url"

	"github.com/newo-ether/filo/internal/protocol"
)

// OpenCode v2 pages are requested newest first. A continuation already
// includes the ordering and cannot carry a second order parameter.
type openCodeProvider struct{ *localReader }

func openCode(_ string) snapshotProvider { return &openCodeProvider{newLocalReader("opencode")} }

type openCodePage[T any] struct {
	Data   []T
	Cursor *struct{ Next *string }
}
type openCodeSession struct {
	ID, ParentID, Title, Subpath string
	Time                         struct{ Updated int64 }
}
type openCodeMessage struct {
	ID, Type, Text string
	Time           struct{ Created *int64 }
	Content        []textPart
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
	for _, row := range raw.Data {
		if !validSessionRef(row.ID) {
			return protocol.SessionPage{}, errors.New("Invalid OpenCode session")
		}
		if row.Title == "" {
			row.Title = row.ID
		}
		page.Sessions = append(page.Sessions, protocol.Session{ID: row.ID, ParentID: row.ParentID, Title: protocol.Text(row.Title), Cwd: row.Subpath, UpdatedAt: float64(row.Time.Updated / 1000)})
	}
	return page, nil
}
func (p *openCodeProvider) Page(ctx context.Context, id, cursor string) (protocol.ConversationPage, error) {
	var raw openCodePage[openCodeMessage]
	var page protocol.ConversationPage
	if !validSessionRef(id) {
		return page, sourceUnsupported()
	}
	if err := p.request(ctx, "session/"+url.PathEscape(id)+"/message"+openCodeQuery(cursor), nil, &raw); err != nil {
		return page, err
	}
	if raw.Data == nil || raw.Cursor == nil || len(raw.Data) > 50 {
		return page, sourceUnsupported()
	}
	page.NextCursor = raw.Cursor.Next
	for i := len(raw.Data) - 1; i >= 0; i-- {
		row := raw.Data[i]
		if row.Type != "user" && row.Type != "assistant" {
			continue
		}
		if row.ID == "" {
			return protocol.ConversationPage{}, sourceUnsupported()
		}
		text := row.Text
		if row.Type == "assistant" {
			text = textContent(row.Content)
		}
		at := protocol.Number(math.NaN())
		if row.Time.Created != nil {
			at = protocol.Number(*row.Time.Created)
		}
		appendNativeText(&page, row.ID, row.Type, text, at)
	}
	return page, nil
}
