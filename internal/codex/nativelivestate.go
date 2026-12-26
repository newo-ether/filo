package codex

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/newo-ether/filo/internal/nativejson"
)

// NativeLiveState projects one already-loaded native thread. It never resumes,
// launches or scans history. Notifications bridge concurrent native reads.
type NativeLiveState struct {
	Rpc         *Rpc
	ID          string
	mu          sync.Mutex
	turn        map[string]any
	hasUser     bool
	version     uint64
	predecessor string
	questions   questionInbox
	edits       approvalEdits
	compactTurn string
	goalOnce    sync.Once
	initialGoal any
}

func (s *NativeLiveState) Receive(method string, params any) {
	fields, _ := nativejson.Fields(params)
	if nativejson.Text(fields["threadId"]) != s.ID {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.edits.observe(method, fields, nativejson.Text(s.turn["id"]))
	s.questions.settle(method, fields)
	if method == "item/completed" {
		s.questions.observeAsync(fields, nativejson.Text(s.turn["id"]))
	}
	switch method {
	case "turn/started", "turn/completed":
		turn, ok := nativejson.Fields(fields["turn"])
		if ok && nativejson.Text(turn["id"]) != "" {
			same := nativejson.Text(turn["id"]) == nativejson.Text(s.turn["id"])
			s.hasUser = nativeTurnHasUser(turn) || same && s.hasUser
			if !same || method == "turn/completed" {
				s.compactTurn = ""
			}
			if !same || method == "turn/completed" {
				s.predecessor = ""
			}
			s.turn = turn
			s.version++
		}
	case "item/started", "item/completed":
		item, _ := nativejson.Fields(fields["item"])
		if item["type"] == "contextCompaction" && fields["turnId"] == s.turn["id"] {
			s.compactTurn = ""
			if method == "item/started" {
				s.compactTurn = nativejson.Text(fields["turnId"])
			}
		}
		if nativejson.Text(item["type"]) == "userMessage" &&
			nativejson.Text(fields["turnId"]) == nativejson.Text(s.turn["id"]) {
			s.hasUser = true
			s.version++
		}
	}
}

// AcceptTurnResponse retains an exact turn/start response when the native owner
// accepted input before this client had a notification subscription. A late
// response cannot replace a newer turn or reopen a terminal turn.
func (s *NativeLiveState) AcceptTurnResponse(result any) {
	s.acceptTurnResponse(result, nil, "")
}

// Capture the terminal predecessor immediately before a new turn/start. Only
// this matching request may advance it when notifications lag the response.
func (s *NativeLiveState) NewTurnObserver() func(any) {
	s.mu.Lock()
	version, prior := s.version, nativejson.Text(s.turn["id"])
	switch nativejson.Text(s.turn["status"]) {
	case "completed", "interrupted", "failed":
	default:
		prior = ""
	}
	s.mu.Unlock()
	return func(result any) { s.acceptTurnResponse(result, &version, prior) }
}
func (s *NativeLiveState) acceptTurnResponse(result any, version *uint64, prior string) {
	fields, _ := nativejson.Fields(result)
	turn, ok := nativejson.Fields(fields["turn"])
	turnID := nativejson.Text(turn["id"])
	if !ok || turnID == "" || nativejson.Text(turn["status"]) == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	currentID := nativejson.Text(s.turn["id"])
	if currentID != "" && currentID != turnID {
		if version == nil || s.version != *version || prior != currentID {
			return
		}
		s.predecessor = prior
	}
	currentStatus := nativejson.Text(s.turn["status"])
	if currentID == turnID && currentStatus != "inProgress" && nativejson.Text(turn["status"]) == "inProgress" {
		return
	}
	s.hasUser = nativeTurnHasUser(turn) || currentID == turnID && s.hasUser
	s.turn = turn
	s.version++
}

// The native protocol has no materialized flag. A thread-specific rejection
// proves that a loaded thread has no turn page. The generic unsupported response
// is usable only while exact in-progress turn evidence supplies live state.
const (
	nativeTurnIndexUnavailable = "list_turns is not supported yet"
	nativePaginatedUnavailable = "paginated_threads is not supported yet"
	nativeUnmaterializedTurns  = "thread %s is not materialized yet; thread/turns/list is unavailable before first user message"
)

func nativeTurnIndexMissing(err error, id string) bool {
	var unavailable *RpcError
	if !errors.As(err, &unavailable) {
		return false
	}
	return unavailable.Code != nil && *unavailable.Code == -32600 &&
		unavailable.Message == fmt.Sprintf(nativeUnmaterializedTurns, id)
}

// State uses the latest bounded native turn page, including in-progress turns.
// A concurrent notification wins over the read that was already in flight.
func (s *NativeLiveState) State(id string) (any, error) {
	if id != s.ID {
		return nil, errors.New("Native task identity mismatch")
	}
	s.mu.Lock()
	version := s.version
	s.mu.Unlock()
	value, err := s.Rpc.RequestTimeout("thread/read", map[string]any{"threadId": id, "includeTurns": false}, 5*time.Second)
	if err != nil {
		return nil, fmt.Errorf("Native thread read failed: %w", err)
	}
	fields, _ := nativejson.Fields(value)
	thread, _ := nativejson.Fields(fields["thread"])
	status, _ := nativejson.Fields(thread["status"])
	kind := nativejson.Text(status["type"])
	if nativejson.Text(thread["id"]) != id || kind == "" || kind == "notLoaded" {
		return nil, errors.New("Native task is no longer loaded")
	}
	value, err = s.Rpc.RequestTimeout("thread/turns/list", map[string]any{
		"threadId": id, "limit": 1, "sortDirection": "desc", "itemsView": "summary",
	}, 5*time.Second)
	materialized := err == nil
	if err != nil && !nativeTurnIndexMissing(err, id) {
		if !nativeTurnIndexUnsupported(err) {
			return nil, fmt.Errorf("Native turn index read failed: %w", err)
		}
		s.mu.Lock()
		active := nativejson.Text(s.turn["status"]) == "inProgress" && nativejson.Text(s.turn["id"]) != ""
		s.mu.Unlock()
		if !active {
			return nil, fmt.Errorf("Native turn index read failed without an active-turn fallback: %w", err)
		}
	}
	if !materialized {
		// The exact unmaterialized response has no turn. The generic response
		// retains only the independently notified active turn and never invents
		// a readable persisted history page.
		s.mu.Lock()
		defer s.mu.Unlock()
		state := map[string]any{"thread": thread, "materialized": false, "hasUser": s.hasUser}
		if s.turn != nil {
			state["turn"] = s.turn
		}
		return state, nil
	}
	fields, _ = nativejson.Fields(value)
	turns, ok := fields["data"].([]any)
	if !ok || len(turns) > 1 {
		return nil, errors.New("Invalid native turn page")
	}
	var latest map[string]any
	if len(turns) > 0 {
		latest, _ = nativejson.Fields(turns[0])
		if nativejson.Text(latest["id"]) == "" || nativejson.Text(latest["status"]) == "" {
			return nil, errors.New("Invalid native turn identity")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	stale := s.predecessor != "" && (latest == nil || nativejson.Text(latest["id"]) == s.predecessor)
	if s.version == version && !stale {
		s.predecessor = ""
		same := nativejson.Text(latest["id"]) == nativejson.Text(s.turn["id"])
		s.hasUser = nativeTurnHasUser(latest) || same && s.hasUser
		s.turn = latest
	}
	// Never turn an active native status with no exact running turn into idle.
	if nativejson.Text(s.turn["status"]) == "inProgress" {
		thread["status"] = map[string]any{"type": "active"}
	}
	state := map[string]any{"thread": thread, "materialized": true, "hasUser": s.hasUser}
	// An absent turn must stay absent. Storing a nil map would make the caller
	// believe a turn exists with no identity, and every projection would then
	// refuse the task state instead of reporting an idle task.
	if s.turn != nil {
		state["turn"] = s.turn
	}
	return state, nil
}

func nativeTurnIndexUnsupported(err error) bool {
	var unavailable *RpcError
	if !errors.As(err, &unavailable) || unavailable.Code == nil {
		return false
	}
	code := *unavailable.Code
	return (code == -32600 || code == -32601) &&
		(unavailable.Message == nativeTurnIndexUnavailable || unavailable.Message == nativePaginatedUnavailable)
}

func nativeTurnHasUser(turn map[string]any) bool {
	items, _ := turn["items"].([]any)
	for _, value := range items {
		item, _ := nativejson.Fields(value)
		if nativejson.Text(item["type"]) == "userMessage" {
			return true
		}
	}
	return false
}
