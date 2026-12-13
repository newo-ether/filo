package service

import (
	"bytes"
	"encoding/json"
	"github.com/newo-ether/filo/internal/protocol"
	"net/url"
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

func TestEncryptedDesktopImageUsesPrivateWorker(t *testing.T) {
	chain := newSourceMutationChain(t, codexCLISource)
	file := writeFile(t, "mobile.png", pngBytes(t))
	msg := &chain.other.page.Messages[0]
	msg.Role = "user"
	msg.AttachmentNames = []string{"mobile.png"}
	msg.ImageLinks = []string{"attachment:0:opaque"}
	msg.UserImagePaths = []string{file}
	proxy := newUserSource(chain.source.worker, codexDesktopSource, nil)
	adapter := Adapter{ID: codexDesktopSource, Family: "codex", Origin: "desktop", Scope: proxy.scope,
		Sessions: &desktopUserSource{proxy}, Capabilities: fixtureCaps(), CapabilitySource: proxy.capabilities}
	_, base, client := encryptedAdapterServer(t, []Adapter{adapter}, nil)
	path := base + "/v1/adapters/" + codexDesktopSource + "/sessions/" + payloadSession
	status, body := adapterRequest(t, client, "GET", path+"?includeMetadata=true", nil, nil)
	var page protocol.ConversationPage
	if status != 200 || json.Unmarshal(body, &page) != nil || len(page.Nodes) == 0 || bytes.Contains(body, Marshal(file)) {
		t.Fatalf("metadata failed %d", status)
	}
	var node protocol.MessageNode
	for _, n := range page.Nodes {
		if n.ID == msg.ID {
			node = n
		}
	}
	request := Marshal([]any{map[string]any{"id": node.ID, "revision": node.Revision, "imageIndex": 0}})
	status, body = adapterRequest(t, client, "GET", path+"/image?messages="+url.QueryEscape(string(request)), nil, nil)
	if status != 200 || !bytes.Equal(body, pngBytes(t)) {
		t.Fatalf("expected exact image, got status %d, %d bytes", status, len(body))
	}
}
