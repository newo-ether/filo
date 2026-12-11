package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
	"github.com/newo-ether/filo/internal/uploads"
)

// completeUpload stores one finished upload through the real store lifecycle:
// Begin reserves the identity, Append writes the bytes, Complete verifies the
// checksum and commits the receipt Resolve later re-reads.
func completeUpload(t *testing.T, store *uploads.Store, name, mime string, content []byte) uploads.Metadata {
	t.Helper()
	sum := sha256.Sum256(content)
	meta, err := store.Begin(uploads.Metadata{Name: name, MIME: mime, Size: int64(len(content)), SHA256: hex.EncodeToString(sum[:])})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(meta.ID, 0, content); err != nil {
		t.Fatal(err)
	}
	done, err := store.Complete(meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	return done
}

func inputItem(t *testing.T, input []any, index int) map[string]any {
	t.Helper()
	item, ok := input[index].(map[string]any)
	if !ok {
		t.Fatalf("input item %d is not an object: %#v", index, input[index])
	}
	return item
}

// TestAttachmentInputResolvesImagesAndFoldsOtherFiles proves the structured
// split: an image becomes a native local-image item whose path the store
// re-derives, every other file stays a text reference, and a store-less or
// unknown identity never reaches native input.
func TestAttachmentInputResolvesImagesAndFoldsOtherFiles(t *testing.T) {
	dir := t.TempDir()
	store, err := uploads.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	image := completeUpload(t, store, "shot.png", "image/png", []byte("image-bytes"))
	pdf := completeUpload(t, store, "paper.pdf", "application/pdf", []byte("pdf-bytes"))

	source := &privateTaskSource{uploads: store}
	input, err := source.attachmentInput("look at these", []string{image.ID, pdf.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(input) != 2 {
		t.Fatalf("input items = %d: %#v", len(input), input)
	}
	textItem := inputItem(t, input, 0)
	if textItem["type"] != "text" {
		t.Fatalf("first item type = %v", textItem["type"])
	}
	folded, ok := textItem["text"].(protocol.Text)
	if !ok {
		t.Fatalf("text item carries %T", textItem["text"])
	}
	if !strings.Contains(string(folded), "Attached files on this computer") || !strings.Contains(string(folded), "paper.pdf") || strings.Contains(string(folded), "shot.png") {
		t.Fatalf("folded text = %q", string(folded))
	}
	imageItem := inputItem(t, input, 1)
	if imageItem["type"] != "localImage" || imageItem["path"] != filepath.Join(dir, image.ID+"-shot.png") {
		t.Fatalf("image item = %#v", imageItem)
	}

	// An image-only draft with blank text carries the request itself.
	input, err = source.attachmentInput("", []string{image.ID})
	if err != nil || len(input) != 1 || inputItem(t, input, 0)["type"] != "localImage" {
		t.Fatalf("image-only draft: %#v %v", input, err)
	}

	// Without a store nothing resolves, and an unknown identity fails at the
	// store boundary instead of producing prose.
	if _, err := (&privateTaskSource{}).attachmentInput("look", []string{image.ID}); err == nil {
		t.Fatal("store-less source resolved attachments")
	}
	if _, err := source.attachmentInput("look", []string{strings.Repeat("e", 32)}); err == nil {
		t.Fatal("unknown identity resolved")
	}
}

// TestAttachmentIDSParseAndPeek pins the peek semantics: both payload keys are
// read without removing them, the wire key is reported, and malformed lists
// are refused before any route acts.
func TestAttachmentIDSParseAndPeek(t *testing.T) {
	ids, wire, err := attachmentIDs(map[string]any{"text": "hello"})
	if ids != nil || wire || err != nil {
		t.Fatalf("missing keys: %v %v %v", ids, wire, err)
	}
	for _, form := range []any{nil, []any{}} {
		ids, wire, err = attachmentIDs(map[string]any{"attachments": form})
		if ids != nil || wire || err != nil {
			t.Fatalf("empty form %v: %v %v %v", form, ids, wire, err)
		}
	}
	input := map[string]any{"attachments": []any{strings.Repeat("a", 32)}, "uploadIds": []any{strings.Repeat("d", 32)}}
	ids, wire, err = attachmentIDs(input)
	if err != nil || !wire || len(ids) != 2 || ids[0] != strings.Repeat("a", 32) || ids[1] != strings.Repeat("d", 32) {
		t.Fatalf("both keys: %v %v %v", ids, wire, err)
	}
	if _, present := input["attachments"]; !present {
		t.Fatal("peek removed the attachments key a fold still needs")
	}
	if _, present := input["uploadIds"]; !present {
		t.Fatal("peek removed the wire key")
	}
	for _, bad := range []map[string]any{
		{"uploadIds": "not-a-list"},
		{"uploadIds": []any{7}},
		{"uploadIds": []any{strings.Repeat("a", 32), 1}},
		{"attachments": []any{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m", "n", "o", "p", "q"}},
	} {
		if _, _, err := attachmentIDs(bad); err == nil {
			t.Fatalf("malformed identities accepted: %v", bad)
		}
	}
	text, clientID, err := structuredText(map[string]any{"text": "", "clientId": payloadSession})
	if err != nil || text != "" || clientID != payloadSession {
		t.Fatalf("structured text: %q %q %v", text, clientID, err)
	}
	if _, _, err := structuredText(map[string]any{"text": "x"}); err == nil {
		t.Fatal("structured text without client identity accepted")
	}
	if _, _, err := structuredText(map[string]any{"text": "x", "clientId": "not-a-uuid"}); err == nil {
		t.Fatal("structured text with non-UUID client accepted")
	}
}

// TestDesktopUserSourceForwardsIdentitiesOnWorkerWire proves the desktop
// wrapper carries raw identities on the worker wire key instead of folding
// them into prose, and the private helper receives them as a structured
// carrier delivery.
func TestDesktopUserSourceForwardsIdentitiesOnWorkerWire(t *testing.T) {
	chain := newSourceMutationChain(t, codexCLISource)
	source := &desktopUserSource{chain.source}
	ids := []string{strings.Repeat("a", 32), strings.Repeat("d", 32)}
	ctx := protocol.WithNativeScopeID(context.Background(), "scope_a")
	if _, _, err := source.CreateWithAttachments(ctx, "describe", ids, payloadSession, protocol.SessionSettings{}); err != nil {
		t.Fatal(err)
	}
	access, err := chain.source.Access(ctx, payloadSession)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.SendWithAttachments(protocol.WithAccessBinding(ctx, access.Binding), payloadSession, "look", ids, payloadSession); err != nil {
		t.Fatal(err)
	}
	writes := chain.writes()
	if len(writes) != 2 {
		t.Fatalf("private writes = %d", len(writes))
	}
	for i, want := range []string{"describe", "look"} {
		body := writes[i].body
		if got, _ := body["text"].(string); got != want {
			t.Fatalf("write %d text = %q, want unfolded %q", i, got, want)
		}
		got, _ := body["uploadIds"].([]any)
		if !reflect.DeepEqual(got, []any{ids[0], ids[1]}) {
			t.Fatalf("write %d uploadIds = %#v", i, body["uploadIds"])
		}
	}
	calls := chain.native.attachmentCalls()
	if len(calls) != 2 || !calls[0].create || calls[0].text != "describe" || !reflect.DeepEqual(calls[0].ids, ids) ||
		calls[1].create || calls[1].id != payloadSession || calls[1].text != "look" || !reflect.DeepEqual(calls[1].ids, ids) {
		t.Fatalf("structured deliveries = %+v", calls)
	}
	if chain.native.dispatches != 2 {
		t.Fatalf("native dispatches = %d", chain.native.dispatches)
	}
}

// TestPublicBoundaryRefusesWireAttachmentKey proves the worker wire key is
// refused on every non-worker boundary, so a public client can never smuggle
// raw upload identities through a plain create or send.
func TestPublicBoundaryRefusesWireAttachmentKey(t *testing.T) {
	native := newAdapterFixture()
	nonworker, err := NewServer(ServerOptions{Token: testToken, Adapters: []Adapter{fixtureAdapter(codexCLISource, native, nil)}})
	if err != nil {
		t.Fatal(err)
	}
	post := func(path string, body map[string]any) int {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		request.Header.Set("Authorization", "Bearer "+testToken)
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		nonworker.ServeHTTP(recorder, request)
		return recorder.Code
	}
	wire := []any{strings.Repeat("a", 32)}
	if status := post("/v1/adapters/codex-cli/sessions", map[string]any{
		"text": "smuggled", "clientId": payloadSession, "nativeScopeId": "scope_a", "uploadIds": wire,
	}); status != http.StatusConflict {
		t.Fatalf("wire key create: %d", status)
	}
	view, err := nonworker.adapters[codexCLISource].view(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	token := view.seal("binding", payloadSession, "binding_a")
	if status := post("/v1/adapters/codex-cli/sessions/"+payloadSession+"/messages", map[string]any{
		"text": "smuggled", "clientId": payloadSession, "accessBinding": token, "uploadIds": wire,
	}); status != http.StatusConflict {
		t.Fatalf("wire key messages: %d", status)
	}
	if native.dispatches != 0 {
		t.Fatalf("refused wire identities dispatched %d writers", native.dispatches)
	}
}

// structuredCarrier records the structured deliveries a legacy server route
// must route to a native AttachmentSource instead of folding.
type structuredCarrier struct {
	*fakeSessions
	mu    sync.Mutex
	calls []structuredAttachmentCall
}

func (c *structuredCarrier) CreateWithAttachments(ctx context.Context, text string, ids []string,
	clientID string, settings protocol.SessionSettings) (protocol.Session, protocol.SendReceipt, error) {
	c.mu.Lock()
	c.calls = append(c.calls, structuredAttachmentCall{create: true, text: text, ids: ids, clientID: clientID})
	c.mu.Unlock()
	return c.Create(ctx, text, clientID, settings)
}

func (c *structuredCarrier) SendWithAttachments(ctx context.Context, id, text string, ids []string,
	clientID string) (protocol.SendReceipt, error) {
	c.mu.Lock()
	c.calls = append(c.calls, structuredAttachmentCall{id: id, text: text, ids: ids, clientID: clientID})
	c.mu.Unlock()
	return c.Send(ctx, id, text, clientID)
}

var _ AttachmentSource = (*structuredCarrier)(nil)

// TestLegacyMutationRoutesChooseCarrierWireOrFold pins the four outcomes one
// messages payload can meet: a native carrier receives the identities raw, a
// wire key without a carrier is refused, identities without any store meet
// the upload wall, and a legacy source with a store keeps the text fold.
func TestLegacyMutationRoutesChooseCarrierWireOrFold(t *testing.T) {
	store, err := uploads.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	image := completeUpload(t, store, "shot.png", "image/png", []byte("image-bytes"))

	cases := []struct {
		name     string
		sessions SessionAPI
		store    *uploads.Store
		body     map[string]any
		want     int
	}{
		{"carrier", &structuredCarrier{fakeSessions: newFakeSessions(0)}, nil,
			map[string]any{"text": "look", "clientId": payloadSession, "attachments": []any{strings.Repeat("a", 32)}}, http.StatusAccepted},
		{"wire-without-carrier", newFakeSessions(0), store,
			map[string]any{"text": "look", "clientId": payloadSession, "uploadIds": []any{strings.Repeat("a", 32)}}, http.StatusConflict},
		{"identities-without-store", newFakeSessions(0), nil,
			map[string]any{"text": "look", "clientId": payloadSession, "attachments": []any{image.ID}}, http.StatusConflict},
		{"fold-with-store", newFakeSessions(0), store,
			map[string]any{"text": "look", "clientId": payloadSession, "attachments": []any{image.ID}}, http.StatusAccepted},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			server, err := NewServer(ServerOptions{Sessions: test.sessions, Token: testToken, Uploads: test.store})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(test.body)
			if err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequest(http.MethodPost, "/v1/sessions/"+payloadSession+"/messages", bytes.NewReader(raw))
			request.Header.Set("Authorization", "Bearer "+testToken)
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			server.ServeHTTP(recorder, request)
			if recorder.Code != test.want {
				t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
			}
			switch sessions := test.sessions.(type) {
			case *structuredCarrier:
				sessions.mu.Lock()
				calls := append([]structuredAttachmentCall(nil), sessions.calls...)
				sessions.mu.Unlock()
				if len(calls) != 1 || calls[0].create {
					t.Fatalf("carrier deliveries = %+v", calls)
				}
				if calls[0].text != "look" || len(calls[0].ids) != 1 || calls[0].ids[0] != strings.Repeat("a", 32) {
					t.Fatalf("carrier delivery = %+v", calls[0])
				}
				if len(sessions.sends) != 1 || sessions.sends[0] != "look" {
					t.Fatalf("carrier native text = %q", sessions.sends)
				}
			case *fakeSessions:
				if test.want != http.StatusAccepted {
					if sessions.mutations != 0 {
						t.Fatalf("refused payload reached native: %d", sessions.mutations)
					}
					return
				}
				if len(sessions.sends) != 1 || !strings.Contains(sessions.sends[0], "Attached files on this computer") || !strings.Contains(sessions.sends[0], "shot.png") {
					t.Fatalf("fold text = %q", sessions.sends)
				}
			}
		})
	}
}
