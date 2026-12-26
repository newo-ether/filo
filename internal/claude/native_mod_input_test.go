//go:build windows

package claude

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
	"golang.org/x/sys/windows"
)

// This opt-in gate runs the shipped Mod and real Go adapter against Claude's
// native CLI loop. Its Anthropic endpoint is a bounded local fixture, so the
// test neither uses an account nor makes a paid model request.
func TestOfficialModNativeContextInput(t *testing.T) {
	if os.Getenv("FILO_CLAUDE_MOD_INPUT_PROBE") != "1" {
		t.Skip("explicit native context-input probe is disabled")
	}
	engine := nativeModTestEngine(t)
	t.Run("absorbed", func(t *testing.T) { verifyNativeQueuedPrompt(t, engine, true) })
	t.Run("next-turn", func(t *testing.T) { verifyNativeQueuedPrompt(t, engine, false) })
}

func verifyNativeQueuedPrompt(t *testing.T, engine string, continueWithTool bool) {
	const model = "claude-haiku-4-5-20251001"
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	root := t.TempDir()
	cwd := filepath.Join(root, "cwd")
	plugin := filepath.Join(root, "mod")
	for _, path := range []string{cwd, plugin} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	fixtureFile := filepath.Join(cwd, "fixture.txt")
	if err := os.WriteFile(fixtureFile, []byte("local native input fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, relative := range []string{".claude-plugin/plugin.json", "hooks/hooks.json", "hooks/register.js", "hooks/desktop.mjs", "hooks/desktop-tools.mjs", "hooks/steering.mjs"} {
		data, err := os.ReadFile(filepath.Join("mod", filepath.FromSlash(relative)))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(plugin, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}

	adapter := fixtureAdapter(t)
	const input = "FILO_NATIVE_CONTEXT_INPUT_2340"
	const clientID = "native-context-client"
	firstRequest := make(chan struct{})
	queued := make(chan struct{})
	var mu sync.Mutex
	var requests []string
	var bridgeActions []string
	var fixtureErr error
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, bridgePrefix) {
			mu.Lock()
			bridgeActions = append(bridgeActions, time.Now().Format(time.RFC3339Nano)+" "+strings.TrimPrefix(r.URL.Path, bridgePrefix))
			mu.Unlock()
			adapter.ServeHTTP(w, r)
			return
		}
		if r.URL.Path != "/v1/messages" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 8*1024*1024+1))
		if err == nil && len(body) > 8*1024*1024 {
			err = fmt.Errorf("oversized model fixture request")
		}
		var request struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		if err == nil {
			err = json.Unmarshal(body, &request)
		}
		if err != nil {
			mu.Lock()
			fixtureErr = err
			mu.Unlock()
			http.Error(w, "invalid local fixture", http.StatusBadRequest)
			return
		}
		// Claude can also send non-streaming background requests summarizing
		// the conversation. Their copy of the text is not another prompt.
		if !request.Stream {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "msg_aux", "type": "message", "role": "assistant", "model": request.Model,
				"content":     []any{map[string]any{"type": "text", "text": "Local fixture"}},
				"stop_reason": "end_turn", "usage": map[string]any{"input_tokens": 10, "output_tokens": 2},
			})
			return
		}
		mu.Lock()
		if request.Model != model {
			fixtureErr = fmt.Errorf("unexpected streaming model %q", request.Model)
		}
		requests = append(requests, string(body))
		index := len(requests)
		mu.Unlock()
		if index == 1 {
			// Hold this in-flight request until the native queue accepts the input.
			close(firstRequest)
			select {
			case <-queued:
			case <-r.Context().Done():
				return
			case <-ctx.Done():
				return
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		event := func(kind string, value map[string]any) {
			value["type"] = kind
			_, _ = fmt.Fprintf(w, "event: %s\ndata: ", kind)
			_ = json.NewEncoder(w).Encode(value)
			_, _ = io.WriteString(w, "\n")
			if flusher != nil {
				flusher.Flush()
			}
		}
		event("message_start", map[string]any{"message": map[string]any{
			"id": fmt.Sprintf("msg_local_%d", index), "type": "message", "role": "assistant", "content": []any{},
			"model": request.Model, "stop_reason": nil, "stop_sequence": nil,
			"usage": map[string]any{"input_tokens": 20, "output_tokens": 0},
		}})
		if index == 1 && continueWithTool {
			event("content_block_start", map[string]any{"index": 0, "content_block": map[string]any{
				"type": "tool_use", "id": "toolu_native_context", "name": "Read", "input": map[string]any{},
			}})
			event("content_block_delta", map[string]any{"index": 0, "delta": map[string]any{
				"type": "input_json_delta", "partial_json": string(mustNativeFixtureJSON(t, map[string]string{"file_path": fixtureFile})),
			}})
			event("content_block_stop", map[string]any{"index": 0})
			event("message_delta", map[string]any{"delta": map[string]any{"stop_reason": "tool_use", "stop_sequence": nil}, "usage": map[string]any{"output_tokens": 10}})
		} else {
			event("content_block_start", map[string]any{"index": 0, "content_block": map[string]any{"type": "text", "text": ""}})
			event("content_block_delta", map[string]any{"index": 0, "delta": map[string]any{"type": "text_delta", "text": fmt.Sprintf("FILO_NATIVE_REPLY_%d", index)}})
			event("content_block_stop", map[string]any{"index": 0})
			event("message_delta", map[string]any{"delta": map[string]any{"stop_reason": "end_turn", "stop_sequence": nil}, "usage": map[string]any{"output_tokens": 10}})
		}
		event("message_stop", map[string]any{})
	}))
	defer func() {
		cancel()
		server.Close()
	}()
	tokenFile := filepath.Join(plugin, "token")
	if err := os.WriteFile(tokenFile, []byte(fixtureToken), 0600); err != nil {
		t.Fatal(err)
	}
	config, err := json.Marshal(map[string]any{"url": server.URL + bridgePrefix,
		"tokenFile": tokenFile, "sources": []string{"claude-code"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugin, "filo-config.json"), config, 0600); err != nil {
		t.Fatal(err)
	}
	name, err := randomNonce()
	if err != nil {
		t.Fatal(err)
	}
	name = "filo-mod-input-" + name[:12]
	// Trust only this disposable directory in its disposable native home. No user
	// configuration is read or changed, and Read remains the sole allowed tool.
	configDir := filepath.Join(root, "config")
	t.Setenv("CLAUDE_CONFIG_DIR", configDir)
	if err := os.MkdirAll(configDir, 0700); err != nil {
		t.Fatal(err)
	}
	projects := map[string]any{}
	for _, path := range []string{cwd, strings.ToLower(cwd), nativeShortFixturePath(cwd)} {
		projects[path] = map[string]any{"hasTrustDialogAccepted": true}
		projects[filepath.ToSlash(path)] = map[string]any{"hasTrustDialogAccepted": true}
		projects[strings.ToLower(filepath.ToSlash(path))] = map[string]any{"hasTrustDialogAccepted": true}
	}
	trust, _ := json.Marshal(map[string]any{"projects": projects})
	if err := os.WriteFile(filepath.Join(configDir, ".claude.json"), trust, 0600); err != nil {
		t.Fatal(err)
	}
	environment := nativeInputFixtureEnvironment(root, server.URL)
	daemon := exec.CommandContext(ctx, engine, "daemon", "run", "--log-file", filepath.Join(root, "daemon.log"))
	daemon.Dir = cwd
	daemon.Env = environment
	daemon.SysProcAttr = nativeProcessAttributes()
	daemon.Stdout, daemon.Stderr = io.Discard, io.Discard
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	daemonDone := make(chan error, 1)
	go func() { daemonDone <- daemon.Wait() }()
	defer func() {
		stopContext, stopCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer stopCancel()
		stop := exec.CommandContext(stopContext, engine, "daemon", "stop", "--any")
		stop.Dir = cwd
		stop.Env = environment
		stop.SysProcAttr = nativeProcessAttributes()
		_ = stop.Run()
		// The stop command acknowledges shutdown before the daemon releases
		// the children using the temporary working directory on Windows.
		select {
		case <-daemonDone:
		case <-stopContext.Done():
			_ = daemon.Process.Kill()
			<-daemonDone
			t.Error("fixture daemon did not stop within the cleanup deadline")
		}
		if err := waitForNativeFixtureRelease(stopContext, cwd); err != nil {
			t.Errorf("fixture working directory still busy: %v", err)
		}
	}()
	for {
		if info, statErr := os.Stat(filepath.Join(configDir, "daemon.status.json")); statErr == nil && info.Size() > 0 {
			break
		}
		select {
		case <-ctx.Done():
			log, _ := os.ReadFile(filepath.Join(root, "daemon.log"))
			entries, _ := os.ReadDir(configDir)
			var names []string
			for _, entry := range entries {
				names = append(names, entry.Name())
			}
			t.Fatalf("isolated native daemon did not become ready; files=%v log=%s", names, log)
		case err := <-daemonDone:
			daemonDone <- err
			t.Fatalf("isolated native daemon exited: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
	}
	keyHelper := filepath.Join(root, "fixture-key.cmd")
	if err := os.WriteFile(keyHelper, []byte("@echo sk-ant-api03-localfixtureonly\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	settings, _ := json.Marshal(map[string]any{"apiKeyHelper": `"` + keyHelper + `"`, "env": map[string]string{
		"ANTHROPIC_BASE_URL": server.URL, "ANTHROPIC_API_KEY": "sk-ant-api03-localfixtureonly",
	}})
	command := exec.CommandContext(ctx, engine, "--bg", "--name", name, "--debug-file", filepath.Join(root, "claude.log"),
		"--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--setting-sources", "",
		"--settings", string(settings), "--plugin-dir", plugin, "--tools", "Read", "--allowedTools", "Read",
		"--model", model, "Local fixture.")
	command.Dir = cwd
	command.Env = environment
	command.SysProcAttr = nativeProcessAttributes()
	output, err := command.CombinedOutput()
	if err != nil {
		current, _ := os.ReadFile(filepath.Join(configDir, ".claude.json"))
		t.Fatalf("isolated native launch failed: %v: %s; native config=%s", err, output, current)
	}
	defer func() {
		if !t.Failed() {
			return
		}
		mu.Lock()
		actions := append([]string(nil), bridgeActions...)
		mu.Unlock()
		debug, _ := os.ReadFile(filepath.Join(root, "claude.log"))
		var diagnostic strings.Builder
		for _, line := range strings.Split(string(debug), "\n") {
			lower := strings.ToLower(line)
			if strings.Contains(lower, "trust") || strings.Contains(lower, "prompt") || strings.Contains(lower, "turn") ||
				strings.Contains(lower, "api") || strings.Contains(lower, "error") || strings.Contains(lower, "warn") ||
				strings.Contains(lower, "surface") || strings.Contains(lower, "background") {
				diagnostic.WriteString(line + "\n")
			}
		}
		text := diagnostic.String()
		if len(text) > 8000 {
			text = text[len(text)-8000:]
		}
		t.Logf("native launcher=%s bridge=%v status=%+v debug=%s", output, actions, adapter.Status(), text)
	}()

	var id, turn, binding string
	for id == "" {
		page, err := adapter.List(ctx, "")
		if err == nil && len(page.Sessions) == 1 {
			id = page.Sessions[0].ID
			access, accessErr := adapter.Access(ctx, id)
			view, readErr := adapter.Read(ctx, id, "", false, nil)
			if accessErr == nil && readErr == nil && view.Runtime != nil && view.Runtime.ActiveTurnID != nil {
				turn, binding = *view.Runtime.ActiveTurnID, access.Binding
			} else {
				id = ""
			}
		} else if err != nil {
			t.Fatal(err)
		}
		if id == "" {
			select {
			case <-ctx.Done():
				t.Fatal("native Mod did not register an active input turn")
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	select {
	case <-firstRequest:
	case <-ctx.Done():
		t.Fatal("native engine did not start the first model request")
	}
	bound := protocol.WithAccessBinding(ctx, binding)
	receipt, err := adapter.Send(bound, id, input, clientID)
	close(queued)
	if err != nil || receipt.ClientID != clientID || receipt.State != "submitted" || receipt.TurnID != "" || receipt.MessageID != "" {
		t.Fatalf("native queue receipt fabricated consumption: %+v %v", receipt, err)
	}
	var receivedTurn string
	for {
		page, readErr := adapter.Read(ctx, id, "", false, nil)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if len(page.InputReceipts) == 1 && page.InputReceipts[0].State == "observed" {
			receivedTurn = page.InputReceipts[0].TurnID
			if receivedTurn == "" || (receivedTurn == turn) != continueWithTool || page.InputReceipts[0].MessageID != "" {
				t.Fatalf("wrong turn for queued input: %+v", page.InputReceipts[0])
			}
			break
		}
		if len(page.InputReceipts) == 1 && page.InputReceipts[0].State == "rejected" {
			mu.Lock()
			count := len(requests)
			deliveries := 0
			for _, request := range requests {
				deliveries += strings.Count(request, input)
			}
			mu.Unlock()
			t.Fatalf("native context was rejected: %+v; model requests=%d deliveries=%d", page.InputReceipts[0], count, deliveries)
		}
		select {
		case <-ctx.Done():
			mu.Lock()
			deliveries := 0
			for _, request := range requests {
				deliveries += strings.Count(request, input)
			}
			mu.Unlock()
			t.Fatalf("native context observation timed out: %+v; deliveries=%d", page.InputReceipts, deliveries)
		case <-time.After(20 * time.Millisecond):
		}
	}
	var page protocol.ConversationPage
	for {
		page, err = adapter.Read(ctx, id, "", false, nil)
		if err == nil && page.Runtime != nil && page.Runtime.Status == "idle" &&
			page.Runtime.CompletedTurnID.Known && page.Runtime.CompletedTurnID.Value != nil && *page.Runtime.CompletedTurnID.Value == receivedTurn {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("native context turn did not complete exactly: %+v", page.Runtime)
		case <-time.After(20 * time.Millisecond):
		}
	}
	if len(page.Queued) != 0 || len(page.InputReceipts) != 1 {
		t.Fatalf("settled input: %d queued, %d receipts", len(page.Queued), len(page.InputReceipts))
	}
	observed := page.InputReceipts[0]
	if observed.State != "observed" || observed.TurnID != receivedTurn || observed.ClientID != clientID || observed.MessageID != "" {
		t.Fatalf("incorrect settled receipt: %+v", observed)
	}
	projected := 0
	for _, row := range page.Messages {
		matchesClient := row.ClientID != nil && *row.ClientID == clientID
		if !matchesClient && !(row.Role == "user" && strings.Contains(string(row.Text), input)) {
			continue
		}
		if row.Role != "user" || string(row.Text) != input {
			t.Fatal("unexpected queued prompt content")
		}
		if continueWithTool {
			// Mid-turn absorption produces one Filo-owned row without a native UUID.
			if !matchesClient || row.TurnID != turn || !strings.HasPrefix(row.ID, "filo-input-") || row.NativeID != "" {
				t.Fatal("absorbed input lost its command, client or running turn")
			}
		} else if !nativeUUID.MatchString(row.NativeID) || row.ID != row.NativeID {
			t.Fatal("next-turn prompt did not use the engine's own message")
		}
		projected++
	}
	if projected != 1 {
		t.Fatalf("queued input appeared in %d rows, want one", projected)
	}
	mu.Lock()
	defer mu.Unlock()
	if fixtureErr != nil || len(requests) != 2 || strings.Contains(requests[0], input) ||
		strings.Count(requests[1], input) != 1 || strings.Contains(requests[1], "toolu_native_context") != continueWithTool {
		t.Fatalf("native model request evidence mismatch: requests=%d fixture error=%v", len(requests), fixtureErr)
	}
	t.Log("shipped Mod and Go adapter confirmed one prompt row and one delivery to the main loopback model")
}

func mustNativeFixtureJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// A background session can keep its working directory open briefly after
// the daemon exits. Check for delete access before TempDir starts cleanup.
func waitForNativeFixtureRelease(ctx context.Context, cwd string) error {
	path, err := windows.UTF16PtrFromString(cwd)
	if err != nil {
		return err
	}
	for {
		h, err := windows.CreateFile(path, windows.DELETE,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
			nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
		if err == nil {
			return windows.CloseHandle(h)
		}
		if err != windows.ERROR_SHARING_VIOLATION {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func nativeShortFixturePath(path string) string {
	input, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return path
	}
	length, err := windows.GetShortPathName(input, nil, 0)
	if err != nil || length == 0 {
		return path
	}
	buffer := make([]uint16, length)
	length, err = windows.GetShortPathName(input, &buffer[0], uint32(len(buffer)))
	if err != nil {
		return path
	}
	return windows.UTF16ToString(buffer[:length])
}

func nativeInputFixtureEnvironment(root, serverURL string) []string {
	blocked := []string{"ANTHROPIC_", "CLAUDE_", "CLAUDECODE", "CLAUDE_CODE_", "AWS_", "GOOGLE_", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NODE_EXTRA_CA"}
	var environment []string
	for _, entry := range os.Environ() {
		name := strings.ToUpper(strings.SplitN(entry, "=", 2)[0])
		blockedEntry := false
		for _, prefix := range blocked {
			blockedEntry = blockedEntry || strings.HasPrefix(name, prefix)
		}
		if !blockedEntry {
			environment = append(environment, entry)
		}
	}
	return append(environment,
		"ANTHROPIC_BASE_URL="+serverURL,
		"ANTHROPIC_API_KEY=sk-ant-api03-localfixtureonly",
		"CLAUDE_CONFIG_DIR="+filepath.Join(root, "config"),
		"DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1", "DISABLE_NONESSENTIAL_MODEL_CALLS=1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
}
