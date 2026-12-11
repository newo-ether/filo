package service

import (
	"context"

	"github.com/newo-ether/filo/internal/protocol"
)

// textInput builds the single native input of a plain text turn.
func textInput(text string) []any {
	return []any{map[string]any{"type": "text", "text": protocol.Text(text), "text_elements": []any{}}}
}

// Create starts one native task on a brand new admitted connection, applies the
// optional drafted settings, and runs its first turn in the same mutation, so a
// created task is never left empty and never has a window where it is
// unpersisted. It is a mutation: browsing never creates a writer.
func (s *TaskSessions) Create(ctx context.Context, text, clientID string,
	settings protocol.SessionSettings) (protocol.Session, protocol.SendReceipt, error) {
	return s.create(ctx, textInput(text), clientID, settings)
}

// Send accepts one user message on an admitted task: it steers the active turn
// when the native runtime reports one, and otherwise starts the next turn. An
// unconfirmed native outcome is reported as such and is never replayed onto
// another writer.
func (s *TaskSessions) Send(ctx context.Context, id, text, clientID string) (protocol.SendReceipt, error) {
	return s.send(ctx, id, textInput(text), clientID)
}

// CreateWithItems starts one native task on a caller-built input, the same way
// Create starts one on a plain text turn. The caller owns the input items: the
// scoped desktop source resolves attachment identities into them before the
// turn exists.
func (s *TaskSessions) CreateWithItems(ctx context.Context, input []any, clientID string,
	settings protocol.SessionSettings) (protocol.Session, protocol.SendReceipt, error) {
	return s.create(ctx, input, clientID, settings)
}

// SendWithItems delivers one caller-built input on an admitted task, the same
// way Send delivers one plain text message.
func (s *TaskSessions) SendWithItems(ctx context.Context, id string, input []any,
	clientID string) (protocol.SendReceipt, error) {
	return s.send(ctx, id, input, clientID)
}
