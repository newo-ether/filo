package codex

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/newo-ether/filo/internal/nativejson"
	"github.com/newo-ether/filo/internal/protocol"
)

const NativeQuestionMethod = "item/tool/requestUserInput"

type pendingQuestion struct {
	asyncID   string
	requestID any
	prompt    protocol.Question
}

func validQuestion(prompt protocol.Question) bool {
	if prompt.TurnID == "" || len(prompt.Questions) == 0 || len(prompt.Questions) > 32 {
		return false
	}
	seen := map[string]bool{}
	for _, item := range prompt.Questions {
		if item.Secret || strings.TrimSpace(item.ID) == "" || seen[item.ID] || strings.TrimSpace(item.Question) == "" || len(item.Options) > 64 {
			return false
		}
		seen[item.ID] = true
		for _, option := range item.Options {
			if strings.TrimSpace(option.Label) == "" {
				return false
			}
		}
	}
	return true
}

func readQuestion(value any) *protocol.Question {
	var prompt protocol.Question
	data := executorEncode(value)
	if len(data) > 65536 || json.Unmarshal(data, &prompt) != nil || !validQuestion(prompt) {
		return nil
	}
	return &prompt
}

// Each inbox belongs to exactly one native connection and is guarded by its
// owner's state mutex. The original request id never crosses the public wire.
type questionInbox []pendingQuestion

func (inbox *questionInbox) add(id any, prompt *protocol.Question) bool {
	switch id.(type) {
	case string, float64, json.Number:
	default:
		return false
	}
	if prompt == nil || len(*inbox) >= 16 {
		return false
	}
	for _, q := range *inbox {
		if q.requestID == id {
			return false
		}
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	prompt.ID = hex.EncodeToString(nonce[:])
	*inbox = append(*inbox, pendingQuestion{requestID: id, prompt: *prompt})
	return true
}

func (inbox *questionInbox) settle(method string, params map[string]any) bool {
	if method == "turn/started" || executorTerminalMethods[method] {
		*inbox = nil
		return false
	}
	if method != "serverRequest/resolved" {
		return false
	}
	for i, q := range *inbox {
		if q.requestID == params["requestId"] {
			*inbox = append((*inbox)[:i], (*inbox)[i+1:]...)
			return true
		}
	}
	return false
}

func (inbox *questionInbox) take(fields map[string]any, thread, turn string) (func(*Rpc) error, error) {
	invalid := rejectExecutor("Native question is unavailable or changed")
	if len(*inbox) == 0 || thread == "" || thread != executorText(fields["threadId"]) || turn == "" || turn != executorText(fields["turnId"]) {
		return nil, invalid
	}
	var answers map[string][]string
	raw := executorEncode(fields["answers"])
	if len(raw) > 65536 || json.Unmarshal(raw, &answers) != nil {
		return nil, invalid
	}
	q := (*inbox)[0]
	if q.prompt.ID != executorText(fields["requestId"]) || q.prompt.TurnID != turn || len(answers) != len(q.prompt.Questions) {
		return nil, invalid
	}
	result := map[string]any{}
	for _, item := range q.prompt.Questions {
		values := answers[item.ID]
		if values == nil || len(values) > 2 {
			return nil, invalid
		}
		result[item.ID] = map[string]any{"answers": values}
	}
	if q.prompt.Approval != "" {
		values := answers["decision"]
		negative, decision := "deny", "decline"
		if q.prompt.CancelTurn {
			negative, decision = "cancel-turn", "cancel"
		}
		if len(values) != 1 || (values[0] != "allow-once" && values[0] != negative) {
			return nil, invalid
		}
		if values[0] == "allow-once" {
			decision = "accept"
		}
		*inbox = (*inbox)[1:]
		return func(rpc *Rpc) error { return rpc.Respond(q.requestID, map[string]any{"decision": decision}) }, nil
	}
	if q.asyncID != "" {
		reply, err := asyncReply(thread, q, answers)
		if err != nil {
			return nil, err
		}
		*inbox = (*inbox)[1:]
		return reply, nil
	}
	*inbox = (*inbox)[1:]
	return func(rpc *Rpc) error { return rpc.Respond(q.requestID, map[string]any{"answers": result}) }, nil
}

// Ignore requests belonging to another client on a shared app-server.
func (e *TaskExecutor) receiveQuestion(id any, value any, methods ...any) {
	params, _ := nativejson.Fields(value)
	thread := executorText(params["threadId"])
	method := any(NativeQuestionMethod)
	if len(methods) > 0 {
		method = methods[0]
	}
	e.mu.Lock()
	prompt := nativePrompt(method, params, e.edits)
	owned := thread != "" && e.id == thread && e.turn != nil && e.turn.id == executorText(params["turnId"]) &&
		e.turn.status == "inProgress" && !e.nativeClosed
	added := owned && e.questions.add(id, prompt)
	e.mu.Unlock()
	if added {
		e.questionChanged(thread)
	} else if owned && prompt == nil && method == NativeQuestionMethod {
		_ = e.rpc.RejectRequest(id, "Unsupported native question")
	}
}

func (e *TaskExecutor) answerQuestion(fields map[string]any) (any, error) {
	e.mu.Lock()
	if e.turn == nil || e.turn.status != "inProgress" || e.nativeClosed {
		e.mu.Unlock()
		return nil, rejectExecutor("Native question is no longer active")
	}
	thread := e.id
	reply, err := e.questions.take(fields, thread, e.turn.id)
	e.mu.Unlock()
	if err != nil {
		return nil, err
	}
	err = reply(e.rpc)
	e.questionChanged(thread)
	if err != nil {
		return nil, err
	}
	return map[string]bool{"answered": true}, nil
}

func (e *TaskExecutor) questionChanged(thread string) {
	packet := map[string]any{"method": "filo/questions/changed", "params": map[string]any{"threadId": thread}}
	for _, socket := range e.socketList() {
		e.write(socket, packet)
	}
}
