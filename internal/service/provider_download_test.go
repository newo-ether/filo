package service

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
	"github.com/newo-ether/filo/internal/uploads"
)

type attachmentFixture struct {
	*workspaceFixture
	store *uploads.Store
}

func (f *attachmentFixture) Page(_ context.Context, _, _ string) (protocol.ConversationPage, error) {
	return protocol.ConversationPage{Messages: []protocol.Message{{
		MessageIdentity: protocol.MessageIdentity{ID: "message", NativeID: "original", TurnID: "turn", Role: "user"},
		Artifacts:       []protocol.Artifact{{Name: "notes.txt", MIME: "text/plain", Reference: strings.Repeat("a", 64)}},
	}}}, nil
}
func (f *attachmentFixture) ReadAttachment(ctx context.Context, id, message, ref string, write nativeStream) error {
	if id != "chat" || message != "original" || ref != strings.Repeat("a", 64) || protocol.NativeScopeID(ctx) != "native-files" {
		return unavailableImage()
	}
	return write(strings.NewReader("sample"), 6)
}
func (f *attachmentFixture) SendWithAttachments(ctx context.Context, id, text string, ids []string, client string) (protocol.SendReceipt, error) {
	files, err := f.store.Resolve(ids)
	if err != nil || len(files) != 1 || files[0].Name != "fixture.txt" || text != "" || id != "chat" || protocol.NativeScopeID(ctx) != "native-files" || protocol.AccessBinding(ctx) == "" {
		return protocol.SendReceipt{}, sourceAccessChanged()
	}
	f.sent <- client
	return protocol.SendReceipt{ClientID: client, TurnID: "remote"}, nil
}
func (f *attachmentFixture) CreateWithAttachments(context.Context, string, []string, string, protocol.SessionSettings) (protocol.Session, protocol.SendReceipt, error) {
	return protocol.Session{}, protocol.SendReceipt{}, sourceUnsupported()
}

func TestNativeFilesFollowOriginalMessageAndBoundWorker(t *testing.T) {
	store, err := uploads.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	f := &attachmentFixture{&workspaceFixture{sent: make(chan string, 2)}, store}
	a := providerAdapter("agora-desktop", "", nil)
	a.Scope = f.Scope
	a.Sessions.(*providerSurface).snapshotProvider = f
	_, base, c := extendedServerWithStore(t, []string{a.ID}, []Adapter{a}, store)
	prefix := base + "/v1/adapters/" + a.ID
	path := prefix + "/sessions/chat"
	code, raw := adapterRequest(t, c, "GET", path+"?includeMetadata=true", nil, nil)
	var page protocol.ConversationPage
	if code != 200 || json.Unmarshal(raw, &page) != nil || page.Access == nil || !page.Access.Capabilities.Uploads || len(page.Nodes) != 1 {
		t.Fatalf("history %d: %s", code, raw)
	}
	n := page.Nodes[0]
	for _, rev := range []string{n.Revision, strings.Repeat("b", 64)} {
		request := Marshal([]any{map[string]any{"id": n.ID, "revision": rev, "imageIndex": 0}})
		code, raw = adapterRequest(t, c, "GET", path+"/image?artifact=true&messages="+url.QueryEscape(string(request)), nil, nil)
		if rev == n.Revision && (code != 200 || !bytes.Equal(raw, []byte("sample"))) || rev != n.Revision && code == 200 {
			t.Fatalf("download %d", code)
		}
	}
	uid := sendUpload(t, c, prefix, page.Access.NativeScopeID)
	const clientID = "d1454e29-3731-4563-8f77-512b0c674300"
	for _, input := range []map[string]any{{"uploadIds": []string{uid}}, {"attachments": []string{"raw"}}, {"attachments": []string{uid}}} {
		input["accessBinding"], input["text"], input["clientId"] = page.Access.Binding, "", clientID
		code, _ = adapterRequest(t, c, "POST", path+"/messages", input, nil)
		want := input["attachments"] != nil && input["attachments"].([]string)[0] == uid
		if (code == 202) != want || (len(f.sent) == 1) != want {
			t.Fatalf("unexpected dispatch %d", code)
		}
	}
}
