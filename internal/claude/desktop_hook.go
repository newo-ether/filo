package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/newo-ether/conch/encryptedhttp"
	"github.com/newo-ether/filo/internal/protocol"
)

// Desktop Code may delegate permission prompts to its stdio host and skip
// the Mod's classic.PermissionRequest callback. A command hook lives for
// exactly one prompt. Closing the local dialog cancels the hook process.
type desktopHook struct {
	ctx      context.Context
	question *protocol.Question
	host     string
	turn     string
	decision chan string
	done     chan bool
}

func (r *registration) currentApproval() *protocol.Question {
	if r.approval != nil {
		return r.approval
	}
	if h := r.frontHook(); h != nil {
		return h.question
	}
	return nil
}

func (r *registration) frontHook() *desktopHook {
	if len(r.hooks) == 0 {
		return nil
	}
	h := r.hooks[0]
	if h.activeFor(r) {
		return h
	}
	return nil
}

func (h *desktopHook) activeFor(r *registration) bool {
	return h.ctx.Err() == nil && r.origin == "desktop" && !r.headless && r.approval == nil && r.activeTurn == h.turn &&
		(h.turn != "" && r.status == "active" || h.turn == "" && r.status == "unknown" && !r.dropped)
}

// Expose only a matching, complete description. Claude-specific permission
// suggestions are never answers. Preserve flags and whitespace inside commands.
func (in desktopHookInput) describe() (string, string) {
	if !in.supported() {
		return "", ""
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(in.Input, &fields) != nil {
		return "", ""
	}
	kind, required := "fileChange", "file_path"
	if in.Tool == "Bash" || in.Tool == "PowerShell" {
		kind, required = "commandExecution", "command"
	}
	var value string
	if json.Unmarshal(fields[required], &value) != nil || strings.TrimSpace(value) == "" {
		return "", ""
	}
	summary := in.Tool + "\n"
	if required == "command" {
		summary += value
		delete(fields, required)
		if len(fields) == 0 {
			return kind, summary
		}
		summary += "\n"
	}
	args, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return "", ""
	}
	return kind, summary + string(args)
}

// Scope to a recent native user prompt even if the Desktop was reattached
// after turn.start. A peer cannot substitute a sibling session's transcript.
func (in desktopHookInput) latestPrompt() bool {
	path, err := scopedTranscriptPath(in.Transcript, in.Session)
	if err != nil || filepath.Base(path) != in.Session+".jsonl" {
		return false
	}
	fi, err := os.Lstat(in.Transcript)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(st, fi) {
		return false
	}
	const limit = 2 << 20
	start := max(int64(0), st.Size()-limit)
	raw, err := io.ReadAll(io.NewSectionReader(f, start, st.Size()-start))
	if err != nil {
		return false
	}
	// Walk backwards without allocating a slice for every newline. The first
	// record in a truncated tail may be a fragment.
	for len(raw) != 0 {
		i := bytes.LastIndexByte(raw, '\n')
		if i < 0 && start != 0 {
			break
		}
		line := bytes.TrimSpace(raw[i+1:])
		raw = raw[:max(i, 0)]
		if len(line) == 0 {
			continue
		}
		var row struct {
			Type, SessionID, TurnPromptID, PromptID, Entrypoint string
			IsSidechain                                         bool
		}
		if json.Unmarshal(line, &row) != nil {
			return false
		}
		if row.Type != "user" || row.IsSidechain {
			continue
		}
		if row.TurnPromptID == "" && row.PromptID == "" {
			continue
		}
		return (row.Entrypoint == "claude-desktop" || row.Entrypoint == "claude-desktop-3p") && row.SessionID == in.Session && (row.TurnPromptID == in.Prompt || row.PromptID == in.Prompt)
	}
	return false
}

func (a *Adapter) desktopHookHandler() http.Handler {
	channel, err := encryptedhttp.New([]byte(a.token), http.HandlerFunc(a.handleDesktopHook))
	if err != nil {
		return http.NotFoundHandler()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil || !net.ParseIP(host).IsLoopback() || r.Header.Get("Origin") != "" {
			http.NotFound(w, r)
			return
		}
		// The normal Mod request budget stays unchanged. A live decision
		// can outlast the short private listener's default write deadline.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(hookTimeout + time.Second))
		channel.ServeHTTP(w, r)
	})
}

func (a *Adapter) handleDesktopHook(w http.ResponseWriter, request *http.Request) {
	var in desktopHookInput
	if a.origin != "desktop" || request.URL.RequestURI() != desktopHookPath || request.Method != "POST" || decodeRequest(request, &in) != nil {
		http.NotFound(w, request)
		return
	}
	kind, summary := in.describe()
	if kind == "" || summary == "" || len(summary) > 24000 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), hookTimeout)
	defer cancel()
	identity := resolveDesktopIdentity(ctx, in.Session)
	if identity == nil || !in.latestPrompt() {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	h := a.beginDesktopHook(ctx, in, identity, kind, summary)
	if h == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	defer a.endDesktopHook(in.Session, h)
	a.changed(in.Session)
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case d := <-h.decision:
			// Recheck both owners after the phone answers. A resumed session
			// or replacement prompt can never collect the old decision.
			ok := false
			if identity.unchanged() && in.latestPrompt() && a.hookCurrent(in.Session, h, true) {
				w.Header().Set("Content-Type", "application/json")
				ok = json.NewEncoder(w).Encode(desktopHookReply{Prompt: in.Prompt, Decision: d}) == nil
			}
			h.done <- ok
			if !ok {
				w.WriteHeader(http.StatusNoContent)
			}
			return
		case <-ctx.Done():
			w.WriteHeader(http.StatusNoContent)
			return
		case <-tick.C:
			if !a.hookCurrent(in.Session, h, false) {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
	}
}

// Wait only for the next Mod heartbeat, giving a native Mod approval priority.
// A hook never creates a registration or lends an anchor to a dormant row.
func (a *Adapter) beginDesktopHook(ctx context.Context, in desktopHookInput, identity *desktopIdentity, kind, summary string) *desktopHook {
	id, err := randomNonce()
	if err != nil {
		return nil
	}
	select {
	case <-ctx.Done():
		return nil
	case <-time.After(1200 * time.Millisecond):
	}
	if !identity.unchanged() || !in.latestPrompt() {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	r, err := a.findLocked(in.Session)
	if err != nil || r.origin != "desktop" || r.headless || a.engineToHost[in.Session] != identity.hostID ||
		r.approval != nil || len(r.hooks) >= 8 || filepath.Clean(r.cwd) != filepath.Clean(in.Cwd) ||
		!(r.status == "active" && r.activeTurn != "" || r.status == "unknown" && r.activeTurn == "" && !r.dropped) {
		return nil
	}
	turn := r.activeTurn
	if turn == "" {
		turn = in.Prompt
	}
	h := &desktopHook{ctx: ctx, host: identity.hostID, question: protocol.NewApproval(id, turn, kind, summary), turn: r.activeTurn, decision: make(chan string), done: make(chan bool, 1)}
	if h.question == nil || ctx.Err() != nil {
		return nil
	}
	if kind == "commandExecution" {
		var args struct{ Command string }
		if json.Unmarshal(in.Input, &args) == nil {
			attachCommandPreview(h.question, len(args.Command))
		}
	}
	r.hooks = append(r.hooks, h)
	return h
}

func (a *Adapter) hookCurrent(id string, h *desktopHook, front bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	r, err := a.findLocked(id)
	if err != nil || !h.activeFor(r) || a.engineToHost[id] != h.host {
		return false
	}
	if front {
		return r.frontHook() == h
	}
	return slices.Contains(r.hooks, h)
}

func (a *Adapter) endDesktopHook(id string, h *desktopHook) {
	a.mu.Lock()
	if r := a.registrations[id]; r != nil {
		if i := slices.Index(r.hooks, h); i >= 0 {
			r.hooks = slices.Delete(r.hooks, i, i+1)
		}
	}
	a.mu.Unlock()
	a.changed(id)
}

func (h *desktopHook) answer(ctx context.Context, d string) error {
	if d != "allow-once" && d != "deny" {
		return errApprovalChanged
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-h.ctx.Done():
		return errApprovalChanged
	case h.decision <- d:
	}
	select {
	case ok := <-h.done:
		if ok {
			return nil
		}
		return errApprovalChanged
	case <-ctx.Done():
		return fmt.Errorf("Claude Desktop permission response unconfirmed: %w", ctx.Err())
	}
}
