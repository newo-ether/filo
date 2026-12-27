package service

import (
	"context"
	"github.com/newo-ether/filo/internal/protocol"
	"github.com/newo-ether/filo/internal/uploads"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceCardsRequireBoundNativeLinks(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "report.pdf"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	body := "[report](report.pdf) [x](../other.pdf) [x](.codex/key.zip) [x](https://example.org/a.mp4) [x](file://host/test.mp4)\n\n::codex-inline-vis{file=\"chart.html\"}\n\n~~~\n::codex-inline-vis{file=\"fake.html\"}\n~~~"
	msg := presentationMessage(protocol.Message{MessageIdentity: protocol.MessageIdentity{Role: "assistant"}, ImageRoot: root, Text: protocol.Text(body)})
	if len(msg.Artifacts) != 2 || msg.Artifacts[0].Name != "report.pdf" || msg.Artifacts[1].Name != "chart.html" {
		t.Fatalf("cards %+v", msg.Artifacts)
	}
	w := httptest.NewRecorder()
	if err := serveArtifact(w, msg, 0); err != nil || w.Body.String() != "fixture" {
		t.Fatal(err)
	}
	if serveArtifact(w, msg, 2) == nil {
		t.Fatal("unbound slot")
	}
	if strings.Contains(string(Marshal(msg)), "Relative") {
		t.Fatal("private path serialized")
	}
}
func TestMediaAndBrowserDirectivesStayInTheirOwnSlots(t *testing.T) {
	root := t.TempDir()
	body := "[open](orbit.mp4)\n\n![movie](orbit.mp4)\n\n![sound](notes.mp3)\n\n![picture](chroma.png)"
	message := presentationMessage(protocol.Message{MessageIdentity: protocol.MessageIdentity{Role: "assistant"}, ImageRoot: root, Text: protocol.Text(body)})
	if len(message.Artifacts) != 2 || message.Artifacts[0].InlineLink != "orbit.mp4" ||
		message.Artifacts[1].InlineLink != "notes.mp3" || len(message.ImageLinks) != 1 || message.ImageLinks[0] != "chroma.png" {
		t.Fatalf("media projection: %+v", message)
	}
	line := `::browser-complete{title="Opened Google in browser"}`
	examples := "\n~~~\n" + line + "\n~~~\n    " + line + "\nexample " + line
	if desktopDirectives(line+examples) != "✓ Opened Google in browser"+examples {
		t.Fatal("standalone browser completion")
	}
	if files := workspaceArtifacts(desktopDirectives(`::browser-complete{title="[x](private.zip)"}`), root); len(files) != 0 {
		t.Fatal("title cannot grant file access")
	}
}

func TestDeferredShellKeepsRealExitCodeWithoutOutput(t *testing.T) {
	for _, code := range []string{"0", "1", "-7"} {
		raw := protocol.Text(`{"output":"` + strings.Repeat("x", 6000) + `","exit_code":` + code + `}`)
		m := protocol.Message{MessageIdentity: protocol.MessageIdentity{ID: "item"}, Activity: &protocol.Activity{
			Type: "tool", ToolName: "execute_shell_command", Result: protocol.Known(raw)}}
		page := protocol.ConversationPage{Messages: []protocol.Message{m}, Nodes: []protocol.MessageNode{MessageNode(m, nil)}}
		previewToolBodies(&page, false)
		a := page.Messages[0].Activity
		if !a.Deferred || string(a.Result.Value) != `{"exit_code":`+code+`}` || m.Activity.Result.Value != raw {
			t.Fatal(code)
		}
	}
}

func TestPreviewDoesNotAlterRevisionOrRetainedTool(t *testing.T) {
	m := protocol.Message{MessageIdentity: protocol.MessageIdentity{ID: "item"}, Activity: &protocol.Activity{Type: "tool", Result: protocol.Known(protocol.Text(strings.Repeat("长", 5000)))}}
	node := MessageNode(m, nil)
	page := protocol.ConversationPage{Messages: []protocol.Message{m}, Nodes: []protocol.MessageNode{node}}
	previewToolBodies(&page, false)
	a := page.Messages[0].Activity
	if !a.Deferred || len(a.Result.Value) > 1027 || page.Nodes[0].Revision != node.Revision || len(m.Activity.Result.Value) != 15000 || m.Activity.Deferred {
		t.Fatal("payload mutation")
	}
}
func TestFirstLineTitleAndExactReceipt(t *testing.T) {
	if initialTitle(textInput("  title  words \nmore")) != "title words" || initialTitle(textInput("C:\\uploads\\photo.png")) != "" {
		t.Fatal("title")
	}
	turn := map[string]any{"items": []any{map[string]any{"type": "userMessage", "clientId": "client", "id": "item"}}}
	if startedMessageID(turn, "other") != "" || startedMessageID(turn, "client") != "item" {
		t.Fatal("wrong input receipt")
	}
}

type desktopControlFixture struct{ *adapterFixture }

func (f desktopControlFixture) DesktopControl(ctx context.Context, id, action string, input map[string]any) error {
	return f.dispatch(ctx, id)
}
func TestEncryptedControlsRequireCurrentBindingAndClosedPreset(t *testing.T) {
	native := newAdapterFixture()
	adapter := fixtureAdapter(codexDesktopSource, native, nil)
	adapter.Origin = "desktop"
	adapter.Sessions = desktopControlFixture{native}
	_, base, client := encryptedAdapterServer(t, []Adapter{adapter}, nil)
	binding := fixtureBinding(t, client, base, codexDesktopSource)
	path := base + "/v1/adapters/" + codexDesktopSource + "/sessions/" + payloadSession + "/"
	for _, step := range []struct {
		action, mode string
		ok           bool
	}{
		{"compact", "", true}, {"permission", "ask", true}, {"permission", "guardian", true}, {"permission", "full", true},
		{"permission", "unknown", false}, {"compact", "full", false},
	} {
		body := map[string]any{"accessBinding": binding}
		if step.mode != "" {
			body["mode"] = step.mode
		}
		if status, data := adapterRequest(t, client, "POST", path+step.action, body, nil); (status == 200) != step.ok {
			t.Fatalf("%v %d %s", step, status, data)
		}
	}
	native.rotate("scope_a", "rotated")
	if status, _ := adapterRequest(t, client, "POST", path+"permission", map[string]any{"accessBinding": binding, "mode": "full"}, nil); status < 400 || native.dispatches != 4 {
		t.Fatal("stale or invalid permission reached native")
	}
}
func TestVideoOnlyDraftIsAFileReference(t *testing.T) {
	store, err := uploads.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	video := completeUpload(t, store, "clip.mp4", "video/mp4", []byte("original-video-bytes"))
	source := &privateTaskSource{uploads: store}
	input, err := source.attachmentInput("", []string{video.ID})
	if err != nil || len(input) != 1 {
		t.Fatal(err)
	}
	item := inputItem(t, input, 0)
	if item["type"] != "text" || string(item["text"].(protocol.Text)) != uploads.References("", []uploads.Metadata{video}) {
		t.Fatal("not a raw reference")
	}
}
