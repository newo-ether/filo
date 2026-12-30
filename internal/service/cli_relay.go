package service

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"
	"time"
)

// Track only the thread selected by an authenticated local TUI on this
// existing relay. The relay still forwards the original bytes unchanged.
// No prompt, response body, settings or credentials survive an observation.
type cliRelaySelections struct {
	mu      sync.Mutex
	next    uint64
	current map[int]*cliRelay
}

type cliRelay struct {
	book      *cliRelaySelections
	pid       int
	connected time.Time
	// Protected by book.mu. A later selection supersedes a delayed response.
	pending   string
	requested string
	confirmed string
	selection cliSelection
	closed    bool
}

func (r *cliRelay) close() {
	if r == nil {
		return
	}
	r.book.mu.Lock()
	defer r.book.mu.Unlock()
	r.closed = true
	if r.book.current[r.pid] == r {
		delete(r.book.current, r.pid)
	}
}

// The OS proof and loopback peer must describe the same live launch.
// A lost connection cannot expose the last task still held by the daemon.
func (b *cliRelaySelections) observe(probe func(context.Context) ([]cliTUIProcess, error)) func(context.Context) ([]cliTUIProcess, error) {
	return func(ctx context.Context) ([]cliTUIProcess, error) {
		live, err := probe(ctx)
		if err != nil {
			return nil, err
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		result := make([]cliTUIProcess, 0, len(live))
		for _, p := range live {
			if p.Remote {
				relay := b.current[p.PID]
				if relay == nil || p.Created.After(relay.connected) || relay.selection.id == "" {
					continue
				}
				p.selection = relay.selection
			}
			result = append(result, p)
		}
		return result, ctx.Err()
	}
}

func (r *cliRelay) request(body []byte) {
	if r == nil || !bytes.Contains(body, []byte("thread/")) {
		return
	}
	var req struct {
		ID     json.RawMessage
		Method string
		Params struct {
			ThreadID  string
			Ephemeral bool
		}
	}
	if json.Unmarshal(body, &req) != nil || !cliRelayRequestID(req.ID) || req.Params.Ephemeral {
		return
	}
	var target string
	switch req.Method {
	case "thread/resume":
		if !taskIDPattern.MatchString(req.Params.ThreadID) {
			return
		}
		target = req.Params.ThreadID
	case "thread/start", "thread/fork":
	default:
		return
	}
	b := r.book
	b.mu.Lock()
	defer b.mu.Unlock()
	if r.closed {
		return
	}
	if b.current == nil {
		b.current = make(map[int]*cliRelay)
	}
	if prior := b.current[r.pid]; prior != nil && prior != r {
		if !r.connected.After(prior.connected) {
			return
		}
		// Retire only the observer. Neither socket is closed by discovery.
		prior.closed = true
	}
	b.current[r.pid] = r
	b.next++
	// When two selections overlap, the first may succeed even if the
	// second fails. Never restore the pre-switch ID in this case.
	if r.pending != "" {
		r.confirmed = ""
	}
	r.pending = string(req.ID)
	r.requested = target
	r.selection = cliSelection{epoch: b.next}
}

func cliRelayRequestID(id json.RawMessage) bool {
	if len(id) == 0 || len(id) > 96 {
		return false
	}
	if id[0] == '"' {
		return len(id) > 2
	}
	return id[0] >= '0' && id[0] <= '9'
}

func (r *cliRelay) response(body []byte) {
	if r == nil {
		return
	}
	b := r.book
	b.mu.Lock()
	expected, epoch := r.pending, r.selection.epoch
	b.mu.Unlock()
	if expected == "" {
		return
	}
	var reply struct {
		ID     json.RawMessage
		Method string
		Error  *struct{}
		Result *struct {
			Thread *struct {
				ID             string
				ParentThreadID *string
				Ephemeral      bool
				ThreadSource   *string
			}
		}
	}
	if json.Unmarshal(body, &reply) != nil || reply.Method != "" || string(reply.ID) != expected {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if r.closed || b.current[r.pid] != r || r.selection.epoch != epoch || r.pending != expected {
		return
	}
	r.pending = ""
	previous := r.confirmed
	r.confirmed = ""
	if reply.Error != nil {
		r.selection.id, r.confirmed = previous, previous
		return
	}
	if reply.Result == nil || reply.Result.Thread == nil {
		return
	}
	t := reply.Result.Thread
	if t.ParentThreadID != nil || t.Ephemeral || (t.ThreadSource != nil && *t.ThreadSource != "user") {
		r.selection.id, r.confirmed = previous, previous
		return
	}
	if !taskIDPattern.MatchString(t.ID) || r.requested != "" && t.ID != r.requested {
		return
	}
	r.selection.id = t.ID
	r.confirmed = t.ID
}
