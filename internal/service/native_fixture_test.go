package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
	"github.com/newo-ether/filo/internal/uploads"
)

// Opt-in: use a disposable native profile whose app was launched normally.
// Never print a native payload, process credential or owner path on failure.
func TestNativeSessionThroughPrivateWorker(t *testing.T) {
	source := os.Getenv("FILO_TEST_NATIVE_SOURCE")
	id := os.Getenv("FILO_TEST_NATIVE_SESSION")
	if source == "" || id == "" {
		t.Skip("requires an open disposable native session")
	}
	if !validSessionRef(id) || sourceProfiles[source].open == nil {
		t.Fatal("unknown session provider")
	}
	a := providerAdapter(source, t.TempDir(), nil)
	if key := os.Getenv("FILO_TEST_AGORA_KEY_PATH"); key != "" && source == "agora-desktop" {
		a.Sessions.(*providerSurface).snapshotProvider.(*agoraProvider).keyPath = key
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	scope, err := a.Scope(ctx)
	if os.Getenv("FILO_TEST_NATIVE_OFFLINE") == "1" {
		if err == nil || scope != "" {
			t.Fatal("source advertised after owner exited")
		}
		_, base, client := extendedServer(t, []string{source}, []Adapter{a})
		code, _ := adapterRequest(t, client, "GET", base+"/v1/adapters/"+source+"/sessions/"+url.PathEscape(id), nil, nil)
		if code >= 200 && code < 300 {
			t.Fatal("offline history was accessible")
		}
		if errors.Is(err, protocol.ErrSessionGone) && code != 404 {
			t.Fatalf("departed live session returned %d, want 404", code)
		}
		t.Logf("closed owner's history is unavailable (%d)", code)
		return
	}
	if err != nil || scope == "" {
		t.Fatalf("native scope unavailable: %v", err)
	}
	var store *uploads.Store
	if os.Getenv("FILO_TEST_NATIVE_UPLOAD") == "1" && os.Getenv("FILO_TEST_NATIVE_DISPOSABLE") == "1" {
		store, err = uploads.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
	}
	_, base, client := extendedServerWithStore(t, []string{source}, []Adapter{a}, store)
	// A live native compaction may stream for up to 80 s. The shared
	// 3 s unit-test budget is only appropriate for synthetic owners.
	client.Timeout = 95 * time.Second
	path := base + "/v1/adapters/" + source + "/sessions"
	code, raw := adapterRequest(t, client, "GET", path, nil, nil)
	var list protocol.SessionPage
	if code != 200 || json.Unmarshal(raw, &list) != nil {
		t.Fatalf("catalog: %d", code)
	}
	found := false
	for _, s := range list.Sessions {
		if s.ID == id && s.Access != nil {
			if sourceProfiles[source].origin == "cli" && s.Access.Capabilities.Create {
				t.Fatal("a CLI advertised session creation")
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("fixture absent (%d rows)", len(list.Sessions))
	}
	path += "/" + url.PathEscape(id)
	read := func() protocol.ConversationPage {
		status, b := adapterRequest(t, client, "GET", path+"?includeActivity=true", nil, nil)
		var page protocol.ConversationPage
		if status != 200 || json.Unmarshal(b, &page) != nil || page.Access == nil {
			t.Fatalf("read: %d", status)
		}
		return page
	}
	page := read()
	if len(page.Messages) == 0 {
		t.Fatal("empty history")
	}
	if want := os.Getenv("FILO_TEST_NATIVE_TEXT"); want != "" {
		seen := false
		for _, m := range page.Messages {
			if m.Role == "assistant" && strings.Contains(string(m.Text), want) {
				seen = true
			}
		}
		if !seen {
			t.Fatal("expected reply absent")
		}
	}
	t.Logf("observed %d native messages through encrypted worker", len(page.Messages))
	if os.Getenv("FILO_TEST_NATIVE_DISPOSABLE") != "1" {
		return
	}
	post := func(action string, arg map[string]any) []byte {
		arg["accessBinding"] = page.Access.Binding
		code, b := adapterRequest(t, client, "POST", path+"/"+action, arg, nil)
		if code != 200 && code != 202 {
			t.Fatalf("%s: %d", action, code)
		}
		t.Logf("%s: confirmed (%d)", action, code)
		return b
	}
	oldMessages := map[string]bool{}
	for _, m := range page.Messages {
		oldMessages[m.ID] = true
	}
	clientID, err := randomUUID()
	if err != nil {
		t.Fatal(err)
	}
	matrix := os.Getenv("FILO_TEST_NATIVE_EFFORT_MATRIX") == "1"
	if matrix || os.Getenv("FILO_TEST_NATIVE_MODELS") == "1" {
		code, b := adapterRequest(t, client, "GET", base+"/v1/adapters/"+source+"/models", nil, nil)
		var models modelsResponse
		if code != 200 || json.Unmarshal(b, &models) != nil || len(models.Models) == 0 {
			t.Fatalf("models: %d", code)
		}
		t.Logf("%d models", len(models.Models))
		if matrix {
			verifyGravityEfforts(t, a, id, models.Models, read, post)
			return
		}
	}
	if name := os.Getenv("FILO_TEST_NATIVE_NAME"); name != "" {
		post("rename", map[string]any{"name": name})
	}
	if model := os.Getenv("FILO_TEST_NATIVE_MODEL"); model != "" {
		settings := map[string]any{"model": model}
		if effort := os.Getenv("FILO_TEST_NATIVE_EFFORT"); effort != "" {
			settings["effort"] = effort
		}
		post("settings", settings)
	}
	if mode := os.Getenv("FILO_TEST_NATIVE_PERMISSION"); mode != "" {
		if mode != "ask" {
			t.Fatal("only ask in live fixtures")
		}
		post("permission", map[string]any{"mode": mode})
		if next := read(); next.Runtime == nil || next.Runtime.Permission != mode {
			t.Fatal("permission did not settle")
		}
	}
	if os.Getenv("FILO_TEST_NATIVE_CREATE") == "1" {
		draft := map[string]any{"text": "Reply only FILO_NEW_CHAT_OK", "clientId": clientID, "nativeScopeId": scope}
		if model := os.Getenv("FILO_TEST_NATIVE_MODEL"); model != "" {
			draft["settings"] = map[string]string{"model": model}
		}
		code, b := adapterRequest(t, client, "POST", base+"/v1/adapters/"+source+"/sessions", draft, nil)
		var created createSessionResponse
		if code != 201 || json.Unmarshal(b, &created) != nil || !validInputReceipt(created.SendReceipt, clientID, true) || created.Access == nil || created.ID == id {
			t.Fatalf("creation: %d", code)
		}
		t.Log("confirmed new session")
		path = base + "/v1/adapters/" + source + "/sessions/" + url.PathEscape(created.ID)
		page = read()
	}
	if os.Getenv("FILO_TEST_NATIVE_COMPACT") == "1" {
		post("compact", map[string]any{})
	}
	if prompt := os.Getenv("FILO_TEST_NATIVE_PROMPT"); prompt != "" {
		var receipt protocol.SendReceipt
		input := map[string]any{"text": prompt, "clientId": clientID}
		if store != nil {
			input["attachments"] = []string{sendUpload(t, client, base+"/v1/adapters/"+source, page.Access.NativeScopeID)}
		}
		b := post("messages", input)
		if json.Unmarshal(b, &receipt) != nil || !validInputReceipt(receipt, clientID, true) {
			t.Fatal("missing native input receipt")
		}
	}
	if os.Getenv("FILO_TEST_NATIVE_ARCHIVE") == "1" {
		post("archive", map[string]any{})
		post("unarchive", map[string]any{})
	}
	wait := os.Getenv("FILO_TEST_NATIVE_EXPECT")
	stop := os.Getenv("FILO_TEST_NATIVE_STOP") == "1"
	decision := os.Getenv("FILO_TEST_NATIVE_DECISION")
	answer := os.Getenv("FILO_TEST_NATIVE_ANSWER")
	sawActive, sawTool, sawInput := false, false, false
	for deadline := time.Now().Add(105 * time.Second); time.Now().Before(deadline); {
		page = read()
		active := page.Runtime != nil && page.Runtime.ActiveTurnID != nil
		sawActive = sawActive || active
		matched := wait == ""
		for _, m := range page.Messages {
			if m.ClientID != nil && *m.ClientID == clientID {
				sawInput = true
				if source == "deepseek-desktop" || source == "deepseek-harness" || source == "opencode" || source == "opencode-desktop" || source == "agora-desktop" {
					ok := false
					for _, ack := range page.InputReceipts {
						if ack.ClientID == clientID && ack.Kind == "submitted_observed" && ack.State == "observed" && ack.MessageID == m.ID && ack.TurnID == m.TurnID {
							ok = true
						}
					}
					if !ok {
						t.Fatal("missing exact observed receipt for native message")
					}
				}
			}
			if !oldMessages[m.ID] && m.Role == "assistant" && strings.Contains(string(m.Text), wait) {
				matched = true
			}
			if m.Activity != nil && m.Activity.Type == "tool" {
				sawTool = true
			}
		}
		if active && stop {
			post("stop", map[string]any{"turnId": *page.Runtime.ActiveTurnID})
			stop = false
		} else if active && decision != "" && page.Runtime.Question != nil {
			q := page.Runtime.Question
			if q.Approval == "" {
				t.Fatal("expected an approval")
			}
			// Accept only these exact disposable fixture requests. Never
			// approve opaque scopes, persistent grants or arbitrary inputs.
			sample := source == "opencode" && q.Approval == "commandExecution" &&
				len(q.Questions) == 1 && q.Questions[0].Question == "read\nsum.cjs"
			arithmetic := source == "antigravity-cli" && q.Approval == "commandExecution" &&
				len(q.Questions) == 1 && q.Questions[0].Question == `node -e "console.log(1201*7)"`
			reviewedWrite := source == "antigravity-cli" && q.Approval == "fileChange" && len(q.Questions) == 1 &&
				q.Questions[0].Question == "write_file\n"+filepath.Join(os.Getenv("USERPROFILE"), "..", "agy-project", "agy-range.cjs")+"\n\nmodule.exports = (n) => {\n  if (n <= 0) return 0;\n  return (n * (n + 1)) / 2;\n};\n"
			if decision != "deny" && !(decision == "allow-once" && (sample || arithmetic || reviewedWrite)) {
				t.Fatal("unexpected fixture approval")
			}
			post("answer", map[string]any{"turnId": q.TurnID, "requestId": q.ID, "answers": map[string][]string{"decision": {decision}}})
			decision = ""
		} else if active && answer != "" && page.Runtime.Question != nil {
			q := page.Runtime.Question
			if q.Approval != "" || len(q.Questions) != 1 || q.Questions[0].Secret || answer != "Filo Aqua" {
				t.Fatal("unexpected question")
			}
			post("answer", map[string]any{"turnId": q.TurnID, "requestId": q.ID, "answers": map[string][]string{q.Questions[0].ID: {answer}}})
			answer = ""
		} else if !active && matched && !stop && decision == "" && answer == "" {
			if os.Getenv("FILO_TEST_NATIVE_DOWNLOAD") == "1" {
				verifyFixtureArtifact(t, client, path)
			}
			t.Logf("settled active=%t, tool=%t, input=%t", sawActive, sawTool, sawInput)
			return
		}
		if !active && sawActive && sawInput && !matched {
			t.Fatal("settled without expected reply")
		}
		time.Sleep(350 * time.Millisecond)
	}
	t.Fatalf("no terminal confirmation, active=%t tool=%t input=%t", sawActive, sawTool, sawInput)
}
