package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

// uploadsDeniedNative denies the session-level upload grant, so the messages
// route meets the same wall a source without attachments advertises.
type uploadsDeniedNative struct{ *adapterFixture }

func (f *uploadsDeniedNative) Access(ctx context.Context, id string) (protocol.SessionAccess, error) {
	access, err := f.adapterFixture.Access(ctx, id)
	access.Capabilities.Uploads = false
	return access, err
}

// TestAdapterAttachmentsEmptyFormsAreNoAttachments pins the client contract
// behind the New Chat failure: a missing key, a JSON null and an empty array
// all carry no attachment and must pass on both the shared gate and the
// legacy messageText fold, even when the source advertises no uploads. The
// empty form is dropped from the payload so no empty array reaches the
// native layer. Only a non-empty array meets the upload wall.
func TestAdapterAttachmentsEmptyFormsAreNoAttachments(t *testing.T) {
	chain := newSourceMutationChain(t, codexCLISource)
	view, err := chain.privateRoot.adapters[codexCLISource].view(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	denied := fixtureCaps()
	denied.Uploads = false
	forms := []struct {
		name  string
		input map[string]any
	}{
		{"missing", map[string]any{"text": "hello"}},
		{"null", map[string]any{"text": "hello", "attachments": nil}},
		{"empty", map[string]any{"text": "hello", "attachments": []any{}}},
	}
	for _, form := range forms {
		input := map[string]any{}
		for key, value := range form.input {
			input[key] = value
		}
		if err := view.attachments(input, denied); err != nil {
			t.Fatalf("%s form met the upload wall: %v", form.name, err)
		}
		if _, present := input["attachments"]; present {
			t.Fatalf("%s form was forwarded instead of dropped", form.name)
		}
		// The legacy fold accepts the same empty forms without a store.
		text, clientID, err := (&Server{}).messageText(map[string]any{
			"text": "hello", "clientId": payloadSession, "attachments": form.input["attachments"]})
		if err != nil || text != "hello" || clientID != payloadSession {
			t.Fatalf("legacy fold %s form: text=%q client=%q err=%v", form.name, text, clientID, err)
		}
	}
	nonEmpty := map[string]any{"text": "hello", "attachments": []any{"upload-token"}}
	err = view.attachments(nonEmpty, denied)
	if err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("non-empty attachments against uploads=false: %v", err)
	}
}

// TestAdapterRoutesAttachmentsGate drives the real create and messages routes
// on a source that advertises no uploads: empty attachment forms create and
// send, a non-empty array is refused before any native dispatch.
func TestAdapterRoutesAttachmentsGate(t *testing.T) {
	newDeniedChain := func(t *testing.T) *sourceMutationChain {
		t.Helper()
		chain := newSourceMutationChain(t, codexCLISource)
		private := chain.privateRoot.adapters[codexCLISource]
		private.Sessions = &uploadsDeniedNative{chain.native.adapterFixture}
		private.Capabilities.Uploads = false
		chain.privateRoot.adapterOrder = nil
		if err := chain.privateRoot.configureAdapters([]Adapter{private.Adapter}); err != nil {
			t.Fatal(err)
		}
		return chain
	}
	post := func(chain *sourceMutationChain, path string, body map[string]any) (int, string) {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(raw)))
		request.Header.Set("Authorization", "Bearer "+strings.Repeat("b", 64))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		chain.privateRoot.ServeHTTP(recorder, request)
		return recorder.Code, recorder.Body.String()
	}
	forms := []struct {
		name  string
		value any
		omit  bool
	}{
		{name: "missing", omit: true},
		{name: "null", value: nil},
		{name: "empty", value: []any{}},
	}
	for _, form := range forms {
		t.Run(form.name, func(t *testing.T) {
			chain := newDeniedChain(t)
			view, err := chain.privateRoot.adapters[codexCLISource].view(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			binding := view.seal("binding", payloadSession, "binding_a")
			createBody := map[string]any{"text": "hello", "clientId": payloadSession, "nativeScopeId": "scope_a"}
			if !form.omit {
				createBody["attachments"] = form.value
			}
			status, body := post(chain, "/v1/adapters/codex-cli/sessions", createBody)
			if status != http.StatusCreated {
				t.Fatalf("create %d %s", status, body)
			}
			messageBody := map[string]any{"text": "hello", "clientId": payloadSession, "accessBinding": binding}
			if !form.omit {
				messageBody["attachments"] = form.value
			}
			status, body = post(chain, "/v1/adapters/codex-cli/sessions/"+payloadSession+"/messages", messageBody)
			if status != http.StatusAccepted {
				t.Fatalf("messages %d %s", status, body)
			}
			if chain.native.dispatches != 2 {
				t.Fatalf("native dispatches=%d", chain.native.dispatches)
			}
		})
	}
	t.Run("non-empty-refused", func(t *testing.T) {
		chain := newDeniedChain(t)
		view, err := chain.privateRoot.adapters[codexCLISource].view(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		binding := view.seal("binding", payloadSession, "binding_a")
		status, body := post(chain, "/v1/adapters/codex-cli/sessions",
			map[string]any{"text": "hello", "clientId": payloadSession, "nativeScopeId": "scope_a", "attachments": []any{"upload-token"}})
		if status < 400 || !strings.Contains(body, "unsupported") {
			t.Fatalf("create accepted attachments on a source without uploads: %d %s", status, body)
		}
		status, body = post(chain, "/v1/adapters/codex-cli/sessions/"+payloadSession+"/messages",
			map[string]any{"text": "hello", "clientId": payloadSession, "accessBinding": binding, "attachments": []any{"upload-token"}})
		if status < 400 || !strings.Contains(body, "unsupported") {
			t.Fatalf("messages accepted attachments on a source without uploads: %d %s", status, body)
		}
		if chain.native.dispatches != 0 {
			t.Fatalf("refused attachments dispatched %d writers", chain.native.dispatches)
		}
	})
}
