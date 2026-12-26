package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/newo-ether/filo/internal/protocol"
)

// Only cold-safe Session Controller methods are used. Browsing never
// activates an agent or starts a second host.
type harnessProvider struct{ *localReader }

func openHarness(_ string) snapshotProvider {
	return &harnessProvider{newLocalReader("deepseek-harness")}
}

func (p *harnessProvider) rpc(ctx context.Context, method string, args any, out any) error {
	var nonce [16]byte
	rand.Read(nonce[:])
	id := hex.EncodeToString(nonce[:])
	input := map[string]any{"type": "client-request", "rpcId": id, "method": method, "payload": map[string]any{"args": args}}
	var reply struct {
		Type, RpcID string
		Result      struct {
			OK    bool
			Value json.RawMessage
		}
	}
	if err := p.request(ctx, method, input, &reply); err != nil {
		return err
	}
	if reply.Type != "server-response" || reply.RpcID != id || !reply.Result.OK || json.Unmarshal(reply.Result.Value, out) != nil {
		return errors.New("Invalid or refused Harness session response")
	}
	return nil
}

type harnessSession struct {
	SessionID, ParentSessionID, Cwd string
	UpdatedAt                       int64
	Projections                     struct{ Values struct{ Title string } }
}

func (p *harnessProvider) Scope(ctx context.Context) (string, error) {
	return p.discover(ctx, func(ctx context.Context) error {
		var probe struct{ Items []json.RawMessage }
		if err := p.rpc(ctx, "session/list", struct{}{}, &probe); err != nil {
			return err
		}
		if probe.Items == nil {
			return sourceUnsupported()
		}
		return nil
	})
}

func (p *harnessProvider) Catalog(ctx context.Context, cursor string) (protocol.SessionPage, error) {
	var raw struct{ Items []harnessSession }
	var page protocol.SessionPage
	if err := p.rpc(ctx, "session/list", struct{}{}, &raw); err != nil {
		return page, err
	}
	if raw.Items == nil {
		return page, sourceUnsupported()
	}
	from := 0
	if cursor != "" {
		for from < len(raw.Items) && raw.Items[from].SessionID != cursor {
			from++
		}
		if from == len(raw.Items) {
			return page, sourceAccessChanged()
		}
	}
	page.Sessions = []protocol.Session{}
	for _, item := range raw.Items[from:] {
		if !validSessionRef(item.SessionID) {
			return protocol.SessionPage{}, sourceUnsupported()
		}
		if len(page.Sessions) == 50 {
			page.NextCursor = &item.SessionID
			break
		}
		title := item.Projections.Values.Title
		if title == "" {
			title = item.SessionID
		}
		page.Sessions = append(page.Sessions, protocol.Session{ID: item.SessionID, ParentID: item.ParentSessionID, Title: protocol.Text(title), Cwd: item.Cwd, UpdatedAt: float64(item.UpdatedAt / 1000)})
	}
	return page, nil
}

type harnessMessage struct {
	ID, Role string
	Content  []textPart
}

func (p *harnessProvider) Page(ctx context.Context, id, cursor string) (protocol.ConversationPage, error) {
	var raw struct {
		Cursor  int64
		HasMore bool
		Records []struct {
			Type  string
			Event struct {
				Type string
				Seq  int64
				Time protocol.Number
				Data json.RawMessage
			}
		}
	}
	var page protocol.ConversationPage
	args := map[string]any{"address": map[string]string{"kind": "session", "sessionId": id}, "maxMessages": 48}
	if cursor != "" {
		cut, before, ok := strings.Cut(cursor, "/")
		bound, err := strconv.ParseInt(cut, 10, 64)
		limit, e := strconv.ParseInt(before, 10, 64)
		if !ok || err != nil || e != nil || limit < 1 || bound < limit {
			return page, sourceUnsupported()
		}
		args["throughSeq"] = bound
		args["beforeSeq"] = limit
	}
	if err := p.rpc(ctx, "session/page", args, &raw); err != nil {
		return page, err
	}
	if raw.Records == nil {
		return page, sourceUnsupported()
	}
	for _, record := range raw.Records {
		e := record.Event
		if record.Type != "event" {
			return protocol.ConversationPage{}, sourceUnsupported()
		}
		var msg harnessMessage
		switch e.Type {
		case "user/message":
			if json.Unmarshal(e.Data, &msg) != nil || msg.Role != "user" {
				return protocol.ConversationPage{}, sourceUnsupported()
			}
		case "assistant/message":
			var data struct{ Message harnessMessage }
			if json.Unmarshal(e.Data, &data) != nil || data.Message.Role != "assistant" {
				return protocol.ConversationPage{}, sourceUnsupported()
			}
			msg = data.Message
		default:
			continue
		}
		if msg.ID == "" {
			return protocol.ConversationPage{}, sourceUnsupported()
		}
		appendNativeText(&page, msg.ID, msg.Role, textContent(msg.Content), e.Time)
	}
	if raw.HasMore {
		if len(raw.Records) == 0 {
			return protocol.ConversationPage{}, sourceUnsupported()
		}
		next := strconv.FormatInt(raw.Cursor, 10) + "/" + strconv.FormatInt(raw.Records[0].Event.Seq, 10)
		if cursor == next {
			return protocol.ConversationPage{}, sourceUnsupported()
		}
		page.NextCursor = &next
	}
	return page, nil
}
