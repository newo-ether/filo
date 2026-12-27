package service

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

// A source supporting branches owns the mapping from visible messages to
// native graph anchors. Only it can atomically check the revision and commit.
type messageActionSource interface {
	MessageAction(context.Context, string, messageAction) (actionReceipt, error)
}

type messageAction struct {
	Action, MessageID, Revision, Text string
}

type actionReceipt struct {
	Accepted        bool   `json:"accepted"`
	TurnID          string `json:"turnId,omitempty"`
	SessionID       string `json:"sessionId,omitempty"`
	TargetMessageID string `json:"targetMessageId,omitempty"`
}

func (a messageAction) payload() map[string]any {
	m := map[string]any{"action": a.Action, "messageId": a.MessageID, "revision": a.Revision}
	if a.Action == "edit" {
		m["text"] = a.Text
	}
	return m
}

func readMessageAction(m map[string]any) (messageAction, bool) {
	var a messageAction
	a.MessageID, _ = m["messageId"].(string)
	a.Revision, _ = m["revision"].(string)
	a.Action, _ = m["action"].(string)
	if !validSessionRef(a.MessageID) || !validSessionRef(a.Revision) {
		return a, false
	}
	switch a.Action {
	case "edit":
		a.Text, _ = m["text"].(string)
		return a, len(m) == 4 && strings.TrimSpace(a.Text) != "" && len(a.Text) <= 256*1024
	case "regenerate", "fork", "forkConversation", "delete", "previous", "next":
		return a, len(m) == 3
	}
	return a, false
}

func (v *adapterView) messageAction(w *tracking, ctx context.Context, id string, input map[string]any) error {
	p, ok := v.Sessions.(messageActionSource)
	if !ok {
		return v.unsupported(w)
	}
	a, valid := readMessageAction(input)
	if !valid {
		return CodexRpcError("Invalid message action", -32602)
	}
	receipt, err := p.MessageAction(ctx, id, a)
	if err != nil {
		return err
	}
	startsTurn := a.Action == "edit" || a.Action == "regenerate"
	target := receipt.TargetMessageID
	if target != "" && ((a.Action != "previous" && a.Action != "next") || target == a.MessageID || !validSessionRef(target)) {
		return sourceAccessChanged()
	}
	if !receipt.Accepted || startsTurn != (receipt.TurnID != "") || len(receipt.TurnID) > 1024 ||
		(a.Action == "fork" || a.Action == "forkConversation") != (receipt.SessionID != "") ||
		receipt.SessionID != "" && (!validSessionRef(receipt.SessionID) || id == receipt.SessionID) {
		return sourceAccessChanged()
	}
	return v.server.respond(w, http.StatusOK, receipt)
}

func (source *userSource) MessageAction(ctx context.Context, id string, a messageAction) (receipt actionReceipt, err error) {
	raw, err := source.callMutation(ctx, id, "message-action", a.payload())
	if err == nil {
		err = json.Unmarshal(raw, &receipt)
	}
	return
}

func (s *providerSurface) MessageAction(ctx context.Context, id string, a messageAction) (actionReceipt, error) {
	p, ok := s.snapshotProvider.(messageActionSource)
	if !ok || s.caps.Controls == nil || !s.caps.Controls.MessageActions {
		return actionReceipt{}, sourceUnsupported()
	}
	result, err := p.MessageAction(ctx, id, a)
	if err == nil && result.Accepted {
		s.changed(id)
	}
	return result, err
}
