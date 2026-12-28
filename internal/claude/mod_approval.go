package claude

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/newo-ether/filo/internal/protocol"
)

// This is the current native permission dialog, never a rule, a queued grant,
// or authority to open a new tool call. The Mod owns the callback and UUID.
type modApproval struct {
	ID           string `json:"id"`
	TurnID       string `json:"turnId"`
	Kind         string `json:"kind"`
	Summary      string `json:"summary"`
	CommandBytes int    `json:"commandBytes,omitempty"`
}

var errApprovalChanged = errors.New("Claude permission request expired or changed")

func (p *modApproval) valid() bool {
	return nativeUUID.MatchString(p.ID) && opaque.MatchString(p.TurnID) &&
		(p.Kind == "commandExecution" || p.Kind == "fileChange") &&
		p.Summary != "" && len(p.Summary) <= 24000
}

func (p *modApproval) question(r *registration) *protocol.Question {
	if p == nil || r.headless || r.status != "active" || r.activeTurn != p.TurnID {
		return nil
	}
	q := protocol.NewApproval(p.ID, p.TurnID, p.Kind, p.Summary)
	attachCommandPreview(q, p.CommandBytes)
	return q
}

// The native command can contain newlines and JSON. The hook identifies the
// exact byte boundary so flags are never parsed out of executable text.
func attachCommandPreview(q *protocol.Question, size int) {
	if q == nil || q.Approval != "commandExecution" || size <= 0 || len(q.Questions) != 1 {
		return
	}
	name, body, ok := strings.Cut(q.Questions[0].Question, "\n")
	if !ok || (name != "Bash" && name != "PowerShell") || size > len(body) || !utf8.ValidString(body[:size]) {
		return
	}
	args := map[string]json.RawMessage{}
	if flags := body[size:]; flags != "" {
		if !strings.HasPrefix(flags, "\n") || json.Unmarshal([]byte(flags), &args) != nil || args == nil || args["command"] != nil || args["shell"] != nil {
			return
		}
	}
	args["command"], _ = json.Marshal(body[:size])
	args["shell"], _ = json.Marshal(name)
	if raw, err := json.Marshal(args); err == nil && len(raw) <= 24000 {
		q.ApprovalTool = &protocol.ApprovalTool{Name: "shell_exec", Arguments: raw}
	}
}

func (r *registration) matchesApproval(c modCommand) bool {
	return !r.headless && r.status == "active" && r.activeTurn == c.TurnID &&
		r.approval != nil && r.approval.ID == c.RequestID && r.approval.TurnID == c.TurnID &&
		(c.Decision == "allow-once" || c.Decision == "deny")
}

func (a *Adapter) Answer(ctx context.Context, id string, input map[string]any) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	engine, entry, err := a.resolveID(ctx, id)
	if err != nil || entry != nil || engine == "" {
		return errApprovalChanged
	}
	id = engine
	requestID, _ := input["requestId"].(string)
	turn, _ := input["turnId"].(string)
	a.mu.Lock()
	r, err := a.findLocked(id)
	var q *protocol.Question
	var hook *desktopHook
	if err == nil && r.nonce == protocol.AccessBinding(ctx) {
		q, hook = r.currentApproval(), r.frontHook()
	}
	a.mu.Unlock()
	if q == nil || requestID != q.ID || turn != q.TurnID {
		return errApprovalChanged
	}
	answers, ok := q.Answers(input["answers"])
	if !ok || len(answers["decision"]) != 1 {
		return errors.New("Expected one Claude permission decision")
	}
	if hook != nil {
		return hook.answer(ctx, answers["decision"][0])
	}
	cmd := modCommand{Operation: "answer", TurnID: turn, RequestID: requestID, Decision: answers["decision"][0]}
	pending, nonce, err := a.queueMutation(ctx, id, cmd)
	if err != nil {
		return err
	}
	defer a.releaseMutation(id, nonce, pending)
	for {
		a.mu.Lock()
		current, findErr := a.findLocked(id)
		same := findErr == nil && current.nonce == nonce && current.pending == pending
		result := pending.result
		valid := same && current.matchesApproval(cmd)
		a.mu.Unlock()
		if same && result != nil && result.OK {
			return nil
		}
		if result != nil || !valid {
			return errApprovalChanged
		}
		select {
		case <-pending.changed:
		case <-ctx.Done():
			return errors.New("Claude permission response unconfirmed")
		}
	}
}
