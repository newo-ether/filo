package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/newo-ether/filo/internal/protocol"
	"github.com/newo-ether/filo/internal/uploads"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type workspaceFixture struct {
	snapshotProvider
	workspace string
	sent      chan string
}

func (f *workspaceFixture) Scope(context.Context) (string, error) { return "native-files", nil }
func (f *workspaceFixture) Send(_ context.Context, _ string, text, client string) (protocol.SendReceipt, error) {
	f.sent <- text
	return protocol.SendReceipt{ClientID: client, TurnID: "turn"}, nil
}
func (f *workspaceFixture) Page(_ context.Context, _, _ string) (protocol.ConversationPage, error) {
	return protocol.ConversationPage{ImageRoot: f.workspace, Messages: []protocol.Message{{
		MessageIdentity: protocol.MessageIdentity{ID: "answer", Role: "assistant", TurnID: "turn"},
		Text:            "[download](export.csv) [hidden](.private.csv) [invalid](../export.csv)",
	}}}, nil
}
func sendUpload(t *testing.T, c *http.Client, path, scope string) string {
	t.Helper()
	digest := sha256.Sum256([]byte("hello"))
	status, raw := adapterRequest(t, c, "POST", path+"/uploads", map[string]any{"name": "fixture.txt", "mime": "text/plain", "size": 5, "sha256": hex.EncodeToString(digest[:]), "nativeScopeId": scope}, nil)
	var meta uploads.Metadata
	if status != 201 || json.Unmarshal(raw, &meta) != nil || meta.ID == "" {
		t.Fatalf("start %d", status)
	}
	dst := path + "/uploads/" + url.PathEscape(meta.ID)
	if status, _ = adapterRequest(t, c, "PUT", dst+"?offset=0", []byte("hello"), nil); status != 200 {
		t.Fatalf("append %d", status)
	}
	if status, _ = adapterRequest(t, c, "POST", dst+"/complete", map[string]any{}, nil); status != 200 {
		t.Fatalf("complete %d", status)
	}
	return meta.ID
}

func TestNativeWorkspaceFilesRequireOriginalSourceAndRevision(t *testing.T) {
	for _, id := range []string{"opencode", "opencode-desktop", "deepseek-harness", "deepseek-desktop", "antigravity-cli", "antigravity-desktop"} {
		t.Run(id, func(t *testing.T) {
			t.Setenv("LOCALAPPDATA", t.TempDir())
			t.Setenv("XDG_DATA_HOME", t.TempDir())
			store, err := uploads.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			payload := []byte("answer\n42")
			f := &workspaceFixture{workspace: filepath.Dir(writeFile(t, "export.csv", payload)), sent: make(chan string, 2)}
			a := providerAdapter(id, "", nil)
			a.Scope = f.Scope
			a.Sessions.(*providerSurface).snapshotProvider = f
			_, base, c := extendedServerWithStore(t, []string{id}, []Adapter{a}, store)
			prefix := base + "/v1/adapters/" + id
			path := prefix + "/sessions/chat"
			code, raw := adapterRequest(t, c, "GET", path+"?includeMetadata=true", nil, nil)
			var p protocol.ConversationPage
			if code != 200 || json.Unmarshal(raw, &p) != nil || len(p.Nodes) != 1 || len(p.Messages) != 1 || len(p.Messages[0].Artifacts) != 1 || p.Access == nil || !p.Access.Capabilities.Uploads || !usesUploadStore([]string{id}) || bytes.Contains(raw, Marshal(f.workspace)) {
				t.Fatalf("files %d: %s", code, raw)
			}
			n := p.Nodes[0]
			for _, rev := range []string{n.Revision, "old"} {
				req := Marshal([]any{map[string]any{"id": n.ID, "revision": rev, "imageIndex": 0}})
				code, raw = adapterRequest(t, c, "GET", path+"/image?artifact=true&messages="+url.QueryEscape(string(req)), nil, nil)
				if (rev == n.Revision) != (code == 200 && bytes.Equal(raw, payload)) || (rev != n.Revision && code == 200) {
					t.Fatalf("download returned %d", code)
				}
			}
			uid := sendUpload(t, c, prefix, p.Access.NativeScopeID)
			code, _ = adapterRequest(t, c, "POST", path+"/messages", map[string]any{"text": "read", "clientId": "d1454e29-3731-4563-8f77-512b0c674300", "accessBinding": p.Access.Binding, "attachments": []string{uid}}, nil)
			if code != 200 && code != 202 || len(f.sent) != 1 {
				t.Fatalf("send %d", code)
			}
			body := strings.Split(<-f.sent, "Attached files on this computer:\n")
			var refs []uploads.Metadata
			if len(body) != 2 || json.Unmarshal([]byte(body[1]), &refs) != nil || len(refs) != 1 || refs[0].Name != "fixture.txt" {
				t.Fatal("lost reference")
			}
			if data, err := os.ReadFile(refs[0].Path); err != nil || string(data) != "hello" {
				t.Fatal("wrong file")
			}
		})
	}
}

// The disposable native workspace already contains this small test document.
// Only the message reference and revision go over the wire.
func verifyFixtureArtifact(t *testing.T, c *http.Client, path string) {
	t.Helper()
	code, raw := adapterRequest(t, c, "GET", path+"?includeMetadata=true", nil, nil)
	var p protocol.ConversationPage
	if code != 200 || json.Unmarshal(raw, &p) != nil {
		t.Fatalf("artifact metadata %d", code)
	}
	for _, m := range p.Messages {
		for i, f := range m.Artifacts {
			if f.Name != "filo-probe.csv" {
				continue
			}
			for _, n := range p.Nodes {
				if m.ID != n.ID {
					continue
				}
				req := Marshal([]any{map[string]any{"id": n.ID, "revision": n.Revision, "imageIndex": i}})
				code, raw = adapterRequest(t, c, "GET", path+"/image?artifact=true&messages="+url.QueryEscape(string(req)), nil, nil)
				if code != 200 || string(raw) != "answer\n42" {
					t.Fatalf("unexpected native file response %d", code)
				}
				t.Log("verified workspace CSV")
				return
			}
		}
	}
	t.Fatal("missing native CSV attachment")
}
