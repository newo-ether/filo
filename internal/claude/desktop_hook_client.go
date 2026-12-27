package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/newo-ether/conch/encryptedhttp"
)

const (
	desktopHookPath = "/v1/claude/desktop/permission"
	hookInputLimit  = 64 << 10
	hookTimeout     = 32 * time.Second
)

// Only these documented PermissionRequest fields leave the hook process.
// In particular, never forward permission suggestions or a whole transcript.
type desktopHookInput struct {
	Event      string          `json:"hook_event_name"`
	Session    string          `json:"session_id"`
	Prompt     string          `json:"prompt_id"`
	Cwd        string          `json:"cwd"`
	Transcript string          `json:"transcript_path"`
	Mode       string          `json:"permission_mode"`
	Agent      string          `json:"agent_id,omitempty"`
	Tool       string          `json:"tool_name"`
	Input      json.RawMessage `json:"tool_input"`
}

type desktopHookReply struct {
	Prompt   string `json:"promptId"`
	Decision string `json:"decision"`
}

func (in desktopHookInput) supported() bool {
	return in.Event == "PermissionRequest" && in.Agent == "" &&
		nativeUUID.MatchString(in.Session) && nativeUUID.MatchString(in.Prompt) &&
		(in.Mode == "default" || in.Mode == "acceptEdits") &&
		(in.Tool == "Bash" || in.Tool == "PowerShell" || in.Tool == "Write" || in.Tool == "Edit") &&
		filepath.IsAbs(in.Cwd) && filepath.IsAbs(in.Transcript) && filepath.Base(in.Transcript) == in.Session+".jsonl" &&
		len(in.Cwd) <= 4096 && len(in.Transcript) <= 4096 && len(in.Input) > 0 && len(in.Input) <= 24000
}

// No decision is the normal fallback. Claude retains the native dialog and
// command lifetime, even when Filo is stopped, being upgraded or unreachable.
func RunDesktopPermission(stdin io.Reader, stdout io.Writer) {
	switch os.Getenv("CLAUDE_CODE_ENTRYPOINT") {
	case "claude-desktop", "claude-desktop-3p":
	default:
		return
	}
	root := os.Getenv("CLAUDE_PLUGIN_ROOT")
	if !filepath.IsAbs(root) || filepath.Base(root) != "filo-observer" {
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	runDesktopPermission(ctx, root, stdin, stdout)
}

func runDesktopPermission(ctx context.Context, root string, stdin io.Reader, stdout io.Writer) {
	body, err := io.ReadAll(io.LimitReader(stdin, hookInputLimit+1))
	var in desktopHookInput
	if err != nil || len(body) > hookInputLimit || !utf8.Valid(body) || json.Unmarshal(body, &in) != nil || !in.supported() {
		return
	}
	var cfg struct {
		URL       string   `json:"url"`
		TokenFile string   `json:"tokenFile"`
		Sources   []string `json:"sources"`
	}
	if json.Unmarshal(readTitleFile(filepath.Join(root, "filo-config.json"), 8192), &cfg) != nil ||
		!slices.Contains(cfg.Sources, "claude-desktop") || !filepath.IsAbs(cfg.TokenFile) ||
		filepath.Base(cfg.TokenFile) != "claude-mod-token" {
		return
	}
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil ||
		u.Path != bridgePrefix || u.RawQuery != "" || u.Fragment != "" {
		return
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1024 || port > 65535 {
		return
	}
	key := strings.TrimSpace(string(readTitleFile(cfg.TokenFile, 128)))
	if !tokenPattern.MatchString(key) {
		return
	}
	data, err := json.Marshal(in)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, hookTimeout+2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1:"+strconv.Itoa(port)+desktopHookPath, bytes.NewReader(data))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	// Authenticate the local worker before disclosing a command or accepting
	// any choice. No proxy, redirect, retry or public gateway credential.
	transport := &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 16 << 10}
	client := &encryptedhttp.Transport{Key: []byte(key), Base: transport}
	res, err := client.RoundTrip(req)
	if err != nil {
		return
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return
	}
	raw, err := encryptedhttp.ReadAllBounded(res.Body, 1024)
	var result desktopHookReply
	if err != nil || ctx.Err() != nil || json.Unmarshal(raw, &result) != nil || result.Prompt != in.Prompt {
		return
	}
	var behavior string
	switch result.Decision {
	case "allow-once":
		behavior = "allow"
	case "deny":
		behavior = "deny"
	default:
		return
	}
	// Emit only the one-time choice. No updatedInput, updatedPermissions,
	// remember flag or operation for the caller to execute.
	_ = json.NewEncoder(stdout).Encode(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "PermissionRequest", "decision": map[string]string{"behavior": behavior},
	}})
}
