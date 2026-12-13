package service

import (
	"bytes"
	"strings"
	"testing"

	"github.com/newo-ether/filo/internal/codex"
)

func TestUserImageFromTypedNativeItem(t *testing.T) {
	path := writeFile(t, "mobile.png", pngBytes(t))
	item := map[string]any{"id": "msg", "type": "userMessage", "content": []any{
		map[string]any{"type": "text", "text": "Photo"},
		map[string]any{"type": "localImage", "path": path},
	}}
	messages := codex.ProjectMessages([]codex.NativeTurn{{ID: "turn", Items: []map[string]any{item}}}, true)
	msg := messages[0]
	if len(msg.ImageLinks) != 1 || !strings.HasPrefix(msg.ImageLinks[0], "attachment:0:") || msg.AttachmentNames[0] != "mobile.png" {
		t.Fatal("bad image identity")
	}
	if bytes.Contains(Marshal(msg), Marshal(path)) || bytes.Contains(Marshal(msg), []byte("UserImagePaths")) {
		t.Fatal("private path exposed")
	}
	index := 0
	w, err := serveImage(t, msg, &index)
	if err != nil || !bytes.Equal(w.Body.Bytes(), pngBytes(t)) {
		t.Fatalf("missing image %v", err)
	}
	index = 1
	_, err = serveImage(t, msg, &index)
	assertUnavailable(t, err)
}
