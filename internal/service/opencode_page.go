package service

import (
	"context"
	"encoding/json"
	"net/url"

	"github.com/newo-ether/filo/internal/protocol"
)

func codeFailureText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var detail struct{ Message string }
	if json.Unmarshal(raw, &detail) == nil {
		return detail.Message
	}
	return ""
}

type codeMeta struct{ FiloClientID string }
type codeInbox struct {
	ID, Type, SessionID string
	Payload             struct {
		Text     string
		Metadata codeMeta
	}
}
type openCodeMessage struct {
	ID, Type, Text, Status, Finish, Outcome string
	Time                                    struct{ Created *int64 }
	Metadata                                codeMeta
	Tokens                                  *codeUsage
	Model                                   codeModelRef
	Error                                   *struct{ Message string }
	Content                                 []struct {
		Type, ID, Name, Text string
		Time                 struct{ Created, Ran, Completed int64 }
		State                struct {
			Status  string
			Error   json.RawMessage
			Input   json.RawMessage
			Content []textPart
		}
	}
}

func (row openCodeMessage) failedIdle() bool {
	return row.Type == "idle" && row.Outcome == "failed" && row.Error != nil && row.Error.Message != ""
}

// OpenCode can put the assistant failure on both the response and its idle
// event. Only collapse adjacent, identical failures, retaining the response.
func (row openCodeMessage) repeatsFailure(previous openCodeMessage) bool {
	return row.failedIdle() && row.ID != "" && previous.Type == "assistant" && previous.ID != "" &&
		previous.Error != nil && previous.Error.Message == row.Error.Message
}

func projectOpenCode(page *protocol.ConversationPage, rows []openCodeMessage) error {
	turn := ""
	for i := len(rows) - 1; i >= 0; i-- {
		row := rows[i]
		if row.ID == "" {
			return sourceUnsupported()
		}
		at := nativeTimestamp(row.Time.Created)
		switch row.Type {
		case "user":
			turn = row.ID
			appendNativeText(page, row.ID, row.Type, row.Text, at)
			page.Messages[len(page.Messages)-1].ClientID = nativeClientID(row.Metadata.FiloClientID)
		case "assistant":
			if turn == "" {
				turn = row.ID
			}
			var parts []sourcePart
			for _, part := range row.Content {
				start := part.Time.Ran
				if start == 0 {
					start = part.Time.Created
				}
				p := sourcePart{ID: part.ID, Name: part.Name, Type: part.Type, Text: part.Text,
					Duration: part.Time.Completed - start, Input: part.State.Input, Output: textContent(part.State.Content)}
				switch part.State.Status {
				case "completed":
					p.Status = "succeeded"
				case "error", "failed":
					p.Status = "failed"
					if p.Output == "" {
						p.Output = codeFailureText(part.State.Error)
					}
				case "running", "pending":
					p.Status = "running"
				}
				if part.Type == "reasoning" && part.Time.Completed == 0 && row.Finish == "" {
					p.Status = "running"
				}
				parts = append(parts, p)
			}
			if row.Error != nil && row.Error.Message != "" {
				parts = append(parts, sourcePart{Type: "error", Text: row.Error.Message})
			}
			appendSourceParts(page, row.ID, turn, at, parts)
		case "compaction":
			if row.Status != "completed" && row.Status != "failed" && row.Status != "running" {
				continue
			}
			if turn == "" {
				turn = row.ID
			}
			page.Messages = append(page.Messages, protocol.Message{MessageIdentity: protocol.MessageIdentity{
				ID: row.ID, NativeID: row.ID, TurnID: turn, Role: "assistant", Timestamp: at, Compaction: row.Status}})
		case "idle":
			if row.failedIdle() && (i+1 == len(rows) || !row.repeatsFailure(rows[i+1])) {
				appendSourceParts(page, row.ID, turn, at, []sourcePart{{Type: "error", Text: row.Error.Message}})
			}
			turn = ""
		}
	}
	return nil
}

// The newest-first native page can end with an idle event that has no
// display row. Never relabel the previous prompt across that edge when the
// session's busy time advances before the next message arrives.
func (row openCodeSession) activeInput(messages []openCodeMessage) string {
	for _, m := range messages {
		switch m.Type {
		case "idle":
			return ""
		case "user":
			if row.Time.Idle > 0 && (m.Time.Created == nil || *m.Time.Created <= row.Time.Idle) {
				return ""
			}
			return m.ID
		}
	}
	return ""
}

func (p *openCodeProvider) live(ctx context.Context, page *protocol.ConversationPage, row openCodeSession, messages []openCodeMessage) error {
	title := row.session().Title
	r := &protocol.Runtime{Status: "idle", Title: &title}
	page.Runtime = r
	if model := row.Model.key(); model != "" {
		r.Model = &model
	}
	if variant := row.Model.Variant; variant != "" && variant != "default" {
		r.Effort = protocol.Known(&variant)
	}
	turn := row.activeTurn()
	if turn == "" {
		return nil
	}
	r.Status, r.ActiveTurnID = "active", &turn
	for i := len(page.Messages) - 1; i >= 0; i-- {
		m := &page.Messages[i]
		if m.Timestamp < protocol.Number(row.Time.Busy) && m.Role == "assistant" {
			break
		}
		if m.Role == "user" && m.ID != row.activeInput(messages) {
			break
		}
		if m.Compaction == "running" {
			r.Compacting = true
		}
		m.TurnID = turn
		if m.Role == "user" {
			break
		}
	}
	projectActiveInput(r, page.Messages)
	path := "session/" + url.PathEscape(row.ID)
	var inbox struct{ Data []codeInbox }
	if err := p.request(ctx, path+"/inbox", nil, &inbox); err != nil {
		return err
	}
	for _, v := range inbox.Data {
		if v.Type == "user" && v.SessionID == row.ID {
			entry := protocol.QueuedInput{ID: v.ID, Text: protocol.Text(v.Payload.Text)}
			if c := nativeClientID(v.Payload.Metadata.FiloClientID); c != nil {
				entry.ClientID = *c
			}
			page.Queued = append(page.Queued, entry)
		}
	}
	pending, err := p.pending(ctx, row, turn, messages)
	if err != nil {
		return err
	}
	if pending != nil {
		r.Question = pending.question
	}
	return nil
}
