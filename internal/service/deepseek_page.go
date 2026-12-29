package service

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/newo-ether/filo/internal/protocol"
)

type harnessPage struct {
	Context        *nativeContext
	Cursor, Before int64
	HasMore        bool
	Records        []struct {
		Type  string
		Event struct {
			Type string
			Seq  int64
			Time protocol.Number
			Data json.RawMessage
		}
	}
}

func (p *harnessProvider) Page(ctx context.Context, id, cursor string) (protocol.ConversationPage, error) {
	var page protocol.ConversationPage
	var raw harnessPage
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
	var row harnessSession
	var err error
	if p.pool == nil {
		err = p.rpc(ctx, "session/page", args, &raw)
	} else {
		row, err = p.lookup(ctx, id, false)
		if err == nil {
			err = row.host.call(ctx, "session/page", args, &raw)
		}
	}
	if err != nil {
		return page, err
	}
	if raw.Records == nil {
		return page, sourceUnsupported()
	}
	if raw.HasMore {
		before := raw.Before
		if before == 0 && len(raw.Records) > 0 {
			before = raw.Records[0].Event.Seq
		}
		next := strconv.FormatInt(raw.Cursor, 10) + "/" + strconv.FormatInt(before, 10)
		if before <= 0 || before > raw.Cursor || cursor == next {
			return page, sourceUnsupported()
		}
		page.NextCursor = &next
	}
	turn, err := projectHarness(&page, raw)
	if err != nil {
		return protocol.ConversationPage{}, err
	}
	page.ImageRoot = row.Cwd
	if cursor == "" && p.pool != nil {
		row.runtime(&page, turn, raw)
		raw.Context.apply(page.Runtime)
	}
	return page, nil
}

// Native tool calls have separate completion records, sometimes many records
// later. Update the original timeline item without duplicating its message.
func projectHarness(page *protocol.ConversationPage, raw harnessPage) (string, error) {
	turn := ""
	pendingUser := -1
	tools := make(map[string]int)
	compact := -1
	for _, record := range raw.Records {
		e := record.Event
		if record.Type != "event" {
			continue
		}
		var data struct {
			harnessMessage
			Turn                    int
			Message                 harnessMessage
			CallID, Name, Arguments string
		}
		switch e.Type {
		case "turn/start", "turn/end", "user/message", "assistant/message", "tool/call", "tool/result", "compaction/start", "compaction/end", "compaction/failed":
		default:
			continue
		}
		if json.Unmarshal(e.Data, &data) != nil {
			return "", sourceUnsupported()
		}
		if data.Turn > 0 {
			turn = strconv.Itoa(data.Turn)
			// Some owners append user/message immediately before turn/start.
			// Replace only that provisional ID, never a previous turn's input.
			if e.Type == "turn/start" && pendingUser >= 0 {
				page.Messages[pendingUser].TurnID = turn
			}
		}
		pendingUser = -1
		seq := "event-" + strconv.FormatInt(e.Seq, 10)
		switch e.Type {
		case "turn/end":
			turn = ""
		case "user/message":
			if data.Source.Kind != "" && data.Source.Kind != "user" {
				continue
			}
			if data.Role != "user" || data.ID == "" {
				return "", sourceUnsupported()
			}
			if turn == "" {
				turn = data.ID
				pendingUser = len(page.Messages)
			}
			appendNativeText(page, data.ID, "user", textContent(data.Content), e.Time)
			m := &page.Messages[len(page.Messages)-1]
			m.TurnID = turn
			m.ClientID = nativeClientID(data.Source.RPCID)
		case "assistant/message":
			msg := data.Message
			if msg.Role != "assistant" || msg.ID == "" {
				return "", sourceUnsupported()
			}
			var parts []sourcePart
			for _, part := range msg.Content {
				if part.Type == "text" || part.Type == "reasoning" {
					parts = append(parts, sourcePart{Type: part.Type, Text: part.Text, Status: "succeeded"})
				}
			}
			appendSourceParts(page, msg.ID, turn, e.Time, parts)
		case "tool/call":
			if data.CallID == "" || data.Name == "" {
				continue
			}
			tools[data.CallID] = len(page.Messages)
			appendSourceParts(page, seq, turn, e.Time, []sourcePart{{Type: "tool", Name: data.Name, Status: "running", Input: json.RawMessage(data.Arguments)}})
		case "tool/result":
			idx, ok := tools[data.Message.ToolCallID]
			if !ok {
				continue
			}
			delete(tools, data.Message.ToolCallID)
			m := &page.Messages[idx]
			m.Activity.State = "succeeded"
			if data.Message.IsError {
				m.Activity.State = "failed"
			}
			m.Activity.Result = protocol.Known(protocol.Text(textContent(data.Message.Content)))
			if e.Time >= m.Timestamp {
				m.Activity.DurationMs = protocol.Known(float64(e.Time - m.Timestamp))
			}
		case "compaction/start", "compaction/end", "compaction/failed":
			if compact < 0 || e.Type == "compaction/start" {
				compact = len(page.Messages)
				ref := turn
				if ref == "" {
					ref = seq
				}
				page.Messages = append(page.Messages, protocol.Message{MessageIdentity: protocol.MessageIdentity{ID: seq, NativeID: seq, TurnID: ref, Timestamp: e.Time, Role: "assistant", Compaction: "running"}})
			}
			if e.Type != "compaction/start" {
				status := "completed"
				if e.Type == "compaction/failed" {
					status = "failed"
				}
				page.Messages[compact].Compaction = status
				compact = -1
			}
		}
	}
	return turn, nil
}

func (row harnessSession) runtime(page *protocol.ConversationPage, turn string, raw harnessPage) {
	title := row.session().Title
	r := &protocol.Runtime{Title: &title, Status: "idle", Compacting: row.Compacting}
	page.Runtime = r
	v := row.Projections.Values
	selection := v.model()
	if name := selection.key(); name != "" {
		r.Model = &name
	}
	if effort := selection.ReasoningEffort; effort != "" {
		r.Effort = protocol.Known(&effort)
	}
	r.Permission = harnessMode(v.Permissions.CurrentValue)
	if row.Running && turn != "" {
		r.ActiveTurnID = &turn
		r.Status = "active"
		projectActiveInput(r, page.Messages)
		if q := row.Question; q != nil && q.ID != "" {
			if q.Approval {
				// NewApproval uses the kind for both the request and its item header.
				tool := raw.approvalPreview(q, turn)
				kind := "commandExecution"
				if tool != nil && (tool.Name == "file_write" || tool.Name == "file_edit") {
					kind = "fileChange"
				}
				r.Question = nativeApproval(q.ID, turn, kind, q.Detail)
				if r.Question != nil {
					r.Question.ApprovalTool = tool
				}
			} else if len(q.Questions) > 0 {
				r.Question = &protocol.Question{ID: q.ID, TurnID: turn, Questions: q.Questions}
			}
		}
	}
	for _, item := range row.Queue {
		if item.Source.Kind != "user" {
			continue
		}
		id := item.ID
		if id == "" {
			id = item.Source.RPCID
		}
		if id == "" {
			continue
		}
		q := protocol.QueuedInput{ID: id, Text: protocol.Text(textContent(item.Content))}
		if client := nativeClientID(item.Source.RPCID); client != nil {
			q.ClientID = *client
		}
		page.Queued = append(page.Queued, q)
	}
}
