package codex

import "testing"

func TestUserAttachmentNamesInHistory(t *testing.T) {
	item := map[string]any{"type": "userMessage", "id": "u", "content": []any{
		map[string]any{"type": "text", "text": "hello"},
		map[string]any{"type": "localImage", "path": "C:\\private\\photo.jpg"},
	}}
	messages := ProjectMessages([]NativeTurn{{ID: "t", Items: []map[string]any{item}}}, true)
	if len(messages) != 1 || messages[0].Text != "hello" || len(messages[0].AttachmentNames) != 1 || messages[0].AttachmentNames[0] != "photo.jpg" {
		t.Fatal("missing display-only attachment")
	}
}
