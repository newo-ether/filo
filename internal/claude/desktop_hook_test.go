package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

type hookCase struct {
	a           *Adapter
	root, nonce string
	in          desktopHookInput
	identity    *desktopIdentity
}

func newHookCase(t *testing.T, status string) *hookCase {
	t.Helper()
	c := &hookCase{identity: desktopIdentityFixture(t), a: nativeOriginFixture(t, "desktop")}
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", home)
	project := filepath.Join(home, "projects", "work")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	c.in = desktopHookInput{Event: "PermissionRequest", Session: fixtureSession, Prompt: fixtureOther, Mode: "default", Cwd: home,
		Transcript: filepath.Join(project, fixtureSession+".jsonl"), Tool: "Bash", Input: json.RawMessage(`{"command":"printf 'x  y'","description":"test fixture"}`)}
	raw := fmt.Sprintf(`{"type":"user","sessionId":%q,"turnPromptId":%q,"entrypoint":"claude-desktop-3p"}`+"\n", fixtureSession, fixtureOther)
	if err := os.WriteFile(c.in.Transcript, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	cli := nativeOriginFixture(t, "terminal")
	bridge := SharedBridge(cli, c.a)
	registerOriginFixture(t, bridge, "terminal", fixtureSession)
	c.nonce = registerOriginFixture(t, bridge, "desktop", fixtureSession)
	r := c.a.registrations[fixtureSession]
	r.status, r.cwd, r.canInput, r.canStop = status, c.in.Cwd, true, true
	if status == "active" {
		r.activeTurn = "live-mod-turn"
	}
	if c.a.engineToHost[fixtureSession] != fixtureHostSession {
		t.Fatal("desktop test identity missing")
	}
	server := httptest.NewServer(bridge)
	t.Cleanup(server.Close)
	c.root = filepath.Join(home, "skills", "filo-observer")
	if err := os.MkdirAll(c.root, 0700); err != nil {
		t.Fatal(err)
	}
	tokenPath := filepath.Join(home, "claude-mod-token")
	config, _ := json.Marshal(map[string]any{"tokenFile": tokenPath, "sources": []string{"claude-desktop"}, "url": server.URL + bridgePrefix})
	for p, body := range map[string][]byte{tokenPath: []byte(fixtureToken), filepath.Join(c.root, "filo-config.json"): config} {
		if err := os.WriteFile(p, body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CLAUDE_PLUGIN_ROOT", c.root)
	return c
}

func (c *hookCase) start(t *testing.T) (context.CancelFunc, <-chan string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
	t.Cleanup(cancel)
	raw, err := json.Marshal(c.in)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan string, 1)
	go func() {
		var out bytes.Buffer
		runDesktopPermission(ctx, c.root, bytes.NewReader(raw), &out)
		done <- out.String()
	}()
	return cancel, done
}

func (c *hookCase) wait(t *testing.T, want bool) *protocol.Question {
	t.Helper()
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		c.a.mu.Lock()
		r := c.a.registrations[fixtureSession]
		v := runtimeView(r)
		caps := c.a.registrationCapabilities(r)
		c.a.mu.Unlock()
		if (v.Question != nil) == want && caps.Controls.Answer == want {
			if want && (v.Status != "active" || v.ActiveTurnID == nil || *v.ActiveTurnID != v.Question.TurnID) {
				t.Fatal("unanswerable prompt")
			}
			if want && *v.ActiveTurnID == fixtureOther && (caps.Stop || caps.IdleSend || caps.ActiveSend != "unsupported") {
				t.Fatal("prompt-only registration acquired other controls")
			}
			return v.Question
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("prompt did not settle to %t", want)
	return nil
}

func (c *hookCase) answer(q *protocol.Question, nonce, d string) error {
	ctx, cancel := context.WithTimeout(protocol.WithAccessBinding(context.Background(), nonce), 2*time.Second)
	defer cancel()
	return c.a.Answer(ctx, fixtureHostSession, map[string]any{"turnId": q.TurnID, "requestId": q.ID, "answers": map[string][]string{"decision": {d}}})
}

func TestDesktopHookEncryptedChoices(t *testing.T) {
	for _, tc := range []struct{ status, choice, want string }{{"active", "allow-once", "allow"}, {"unknown", "deny", "deny"}} {
		t.Run(tc.choice, func(t *testing.T) {
			c := newHookCase(t, tc.status)
			_, done := c.start(t)
			q := c.wait(t, true)
			if q.Approval != "commandExecution" || !strings.Contains(q.Questions[0].Question, "x  y") ||
				!strings.Contains(q.Questions[0].Question, "test fixture") {
				t.Fatal("approval summary incomplete")
			}
			if c.answer(q, "stale", tc.choice) == nil || c.answer(q, c.nonce, "allow-always") == nil {
				t.Fatal("invalid approval accepted")
			}
			if tc.status == "unknown" {
				ctx := protocol.WithAccessBinding(context.Background(), c.nonce)
				if _, _, err := c.a.queueMutation(ctx, fixtureSession, modCommand{Operation: "send", ClientID: "later", Text: "later"}); err == nil {
					t.Fatal("permission without a native turn enabled send")
				}
			}
			if err := c.answer(q, c.nonce, tc.choice); err != nil {
				t.Fatal(err)
			}
			want := fmt.Sprintf(`{"hookSpecificOutput":{"decision":{"behavior":%q},"hookEventName":"PermissionRequest"}}`, tc.want)
			if result := strings.TrimSpace(<-done); result != want {
				t.Fatalf("unexpected output %q", result)
			}
			c.wait(t, false)
			if c.answer(q, c.nonce, tc.choice) == nil {
				t.Fatal("replayed decision")
			}
		})
	}
}

func TestDesktopHookLocalAnswerTurnAndIdentity(t *testing.T) {
	for _, end := range []string{"local", "new-turn", "unmounted", "record-replaced", "next-prompt", "revoked", "unmapped"} {
		t.Run(end, func(t *testing.T) {
			c := newHookCase(t, "active")
			cancel, done := c.start(t)
			q := c.wait(t, true)
			switch end {
			case "local":
				cancel()
			case "new-turn", "unmounted":
				c.a.mu.Lock()
				r := c.a.registrations[fixtureSession]
				if end == "unmounted" {
					r.headless = true
				} else {
					r.activeTurn = "another-turn"
				}
				c.a.mu.Unlock()
			case "unmapped":
				c.a.mu.Lock()
				delete(c.a.engineToHost, fixtureSession)
				c.a.mu.Unlock()
			case "revoked":
				registerOriginFixture(t, c.a, "desktop", fixtureSession)
			case "record-replaced", "next-prompt":
				if end == "record-replaced" {
					writeDesktopIdentityFixture(t, c.identity.path, fixtureHostSession, fixtureOther)
				} else if err := os.WriteFile(c.in.Transcript, []byte(`{"type":"user","promptId":"new"}`), 0600); err != nil {
					t.Fatal(err)
				}
				if c.answer(q, c.nonce, "allow-once") == nil {
					t.Fatal("identity change did not prevent decision")
				}
			}
			if out := <-done; out != "" {
				t.Fatal("a local or changed request caused an external decision")
			}
			c.wait(t, false)
			if c.answer(q, c.nonce, "allow-once") == nil {
				t.Fatal("expired card accepted")
			}
		})
	}
}

func TestDesktopHookInputScopeAndBoundaries(t *testing.T) {
	c := newHookCase(t, "active")
	sample := c.in
	for _, mutate := range []func(*desktopHookInput){
		func(in *desktopHookInput) { in.Tool = "Task" }, func(in *desktopHookInput) { in.Event = "PreToolUse" },
		func(in *desktopHookInput) { in.Mode = "auto" }, func(in *desktopHookInput) { in.Agent = "child" },
		func(in *desktopHookInput) { in.Transcript = "relative" }, func(in *desktopHookInput) { in.Prompt = "" },
		func(in *desktopHookInput) { in.Input = json.RawMessage(`{"command":" "}`) },
		func(in *desktopHookInput) {
			in.Input = json.RawMessage(`{"command":"` + strings.Repeat("x", 24001) + `"}`)
		},
	} {
		in := sample
		mutate(&in)
		if kind, _ := in.describe(); kind != "" {
			t.Fatal("invalid operation admitted")
		}
	}
	in := sample
	in.Mode = "acceptEdits"
	in.Tool = "Edit"
	in.Input = json.RawMessage(`{"file_path":"folder/a","old_string":"old","new_string":"new"}`)
	kind, summary := in.describe()
	if kind != "fileChange" || !strings.Contains(summary, "old_string") || !strings.Contains(summary, "new_string") {
		t.Fatal(summary)
	}
	in = sample
	in.Prompt = fixtureSession
	if in.latestPrompt() {
		t.Fatal("unrelated prompt matched")
	}
	raw, _ := json.Marshal(sample)
	for _, entry := range []string{"cli", "sdk-cli", ""} {
		t.Setenv("CLAUDE_CODE_ENTRYPOINT", entry)
		var out bytes.Buffer
		RunDesktopPermission(bytes.NewReader(raw), &out)
		if out.Len() != 0 {
			t.Fatal("intercepted non-Desktop input")
		}
	}
	h := SharedBridge(c.a)
	for _, route := range []string{desktopHookPath, bridgePrefix + "permission"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, route, bytes.NewReader(raw))
		req.RemoteAddr = "127.0.0.1:3038"
		h.ServeHTTP(rec, req)
		if rec.Code == 200 {
			t.Fatal("plaintext acceptance")
		}
	}
}
