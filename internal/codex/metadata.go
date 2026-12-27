package codex

import (
	"encoding/json"
	"errors"
	"sync"

	"github.com/newo-ether/filo/internal/nativejson"
	"github.com/newo-ether/filo/internal/protocol"
)

// NativeMetadata exposes peripheral native APIs only. It has no create, resume,
// turn, stop, signal or retry operation and owns no original Desktop process.
type NativeMetadata struct {
	rpc      hostReader
	mu       sync.Mutex
	draining bool
	writes   int
}

func NewNativeMetadata(rpc hostReader) *NativeMetadata { return &NativeMetadata{rpc: rpc} }

func (m *NativeMetadata) beginMutation() (func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.draining {
		return nil, metadataClosing()
	}
	m.writes++
	return func() { m.mu.Lock(); m.writes--; m.mu.Unlock() }, nil
}

func metadataClosing() *RpcError {
	return &RpcError{Message: "Filo auxiliary service is shutting down", Code: f64(-32600)}
}

type metadataThread struct {
	ID        string         `json:"id"`
	Name      *protocol.Text `json:"name"`
	Preview   *protocol.Text `json:"preview"`
	Cwd       *string        `json:"cwd"`
	UpdatedAt float64        `json:"updatedAt"`
	Status    *struct {
		Type *string `json:"type"`
	} `json:"status"`
}

func (thread metadataThread) session() protocol.Session {
	var title protocol.Text
	if thread.Name != nil {
		title = *thread.Name
	}
	if title == "" && thread.Preview != nil {
		title = *thread.Preview
	}
	if title == "" {
		title = protocol.Text(thread.ID)
	}
	var status *string
	if thread.Status != nil {
		status = thread.Status.Type
	}
	cwd := ""
	if thread.Cwd != nil {
		cwd = *thread.Cwd
	}
	return protocol.Session{ID: thread.ID, Title: title, Cwd: cwd, UpdatedAt: thread.UpdatedAt, Status: protocol.Known(status)}
}

func decodeMetadata(value any, result any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(encoded, result)
}

func (m *NativeMetadata) Rename(id, name string) (protocol.Session, error) {
	finish, err := m.beginMutation()
	if err != nil {
		return protocol.Session{}, err
	}
	defer finish()
	if trimJSWhitespace(name) == "" || utf16Len(name) > 4096 {
		return protocol.Session{}, &RpcError{Message: "Expected a task name", Code: f64(-32602)}
	}
	if _, err := m.rpc.Request("thread/name/set", map[string]any{"threadId": id, "name": protocol.Text(name)}); err != nil {
		return protocol.Session{}, err
	}
	value, err := m.rpc.Request("thread/read", map[string]any{"threadId": id})
	if err != nil {
		return protocol.Session{}, err
	}
	var response struct {
		Thread metadataThread `json:"thread"`
	}
	if err := decodeMetadata(value, &response); err != nil {
		return protocol.Session{}, err
	}
	if response.Thread.ID != id {
		return protocol.Session{}, errors.New("Native rename target is unconfirmed")
	}
	return response.Thread.session(), nil
}

func (m *NativeMetadata) Archive(id string) (string, error) {
	finish, err := m.beginMutation()
	if err != nil {
		return "", err
	}
	defer finish()
	value, err := m.rpc.Request("thread/read", map[string]any{"threadId": id, "includeTurns": false})
	if err != nil {
		return "", err
	}
	var response struct {
		Thread metadataThread `json:"thread"`
	}
	if err := decodeMetadata(value, &response); err != nil {
		return "", err
	}
	if response.Thread.ID != id || response.Thread.Cwd == nil {
		return "", errors.New("Native archive target is unavailable")
	}
	if _, err := m.rpc.Request("thread/archive", map[string]any{"threadId": id}); err != nil {
		return "", err
	}
	return *response.Thread.Cwd, nil
}

// maxModelPages bounds the model/list cursor walk against a server that never ends it.
const maxModelPages = 100

// Models returns the complete native model catalog. model/list is paginated, so
// every page is read by following nextCursor until the server returns none.
func (m *NativeMetadata) Models() ([]protocol.Model, error) {
	models := []protocol.Model{}
	seen := map[string]struct{}{}
	params := map[string]any{}
	for page := 0; ; page++ {
		if page == maxModelPages {
			return nil, errors.New("Native model catalog did not end")
		}
		value, err := m.rpc.Request("model/list", params)
		if err != nil {
			return nil, err
		}
		pageModels, next, err := decodeModelPage(value)
		if err != nil {
			return nil, err
		}
		models = append(models, pageModels...)
		if next == nil || *next == "" {
			return models, nil
		}
		if _, repeated := seen[*next]; repeated {
			return nil, errors.New("Native model cursor did not advance")
		}
		seen[*next] = struct{}{}
		params = map[string]any{"cursor": *next}
	}
}

// decodeModelPage converts one model/list page and returns its next cursor.
func decodeModelPage(value any) ([]protocol.Model, *string, error) {
	var response struct {
		NextCursor *string `json:"nextCursor"`
		Data       []struct {
			Model                     string        `json:"model"`
			DisplayName               protocol.Text `json:"displayName"`
			IsDefault                 bool          `json:"isDefault"`
			SupportedReasoningEfforts []struct {
				ReasoningEffort string `json:"reasoningEffort"`
			} `json:"supportedReasoningEfforts"`
			DefaultReasoningEffort protocol.Optional[*string] `json:"defaultReasoningEffort"`
			ServiceTiers           []protocol.ServiceTier     `json:"serviceTiers"`
			DefaultServiceTier     protocol.Optional[*string] `json:"defaultServiceTier"`
		} `json:"data"`
	}
	if err := decodeMetadata(value, &response); err != nil {
		return nil, nil, err
	}
	if response.Data == nil {
		return nil, nil, errors.New("Native model catalog is unavailable")
	}
	models := make([]protocol.Model, 0, len(response.Data))
	for _, native := range response.Data {
		var efforts []string
		if native.SupportedReasoningEfforts != nil {
			efforts = make([]string, 0, len(native.SupportedReasoningEfforts))
			for _, effort := range native.SupportedReasoningEfforts {
				efforts = append(efforts, effort.ReasoningEffort)
			}
		}
		models = append(models, protocol.Model{ID: native.Model, Name: native.DisplayName, IsDefault: native.IsDefault,
			ReasoningEfforts: efforts, DefaultReasoningEffort: native.DefaultReasoningEffort, ServiceTiers: native.ServiceTiers, DefaultServiceTier: native.DefaultServiceTier})
	}
	return models, response.NextCursor, nil
}

// maxLoadedThreads bounds one live catalog read. A daemon holds far fewer
// threads in memory than its on-disk catalog.
const maxLoadedThreads = 100

// maxLoadedPages bounds the loaded-thread cursor walk against a server that
// never ends it.
const maxLoadedPages = 8

// LoadedThreads reads the threads this native host currently holds in memory,
// including a thread whose catalog row is not written yet. It never resumes,
// materializes or starts anything. A thread that cannot be read is skipped,
// because the read-only catalog still lists it.
func (m *NativeMetadata) LoadedThreads() ([]protocol.Session, error) {
	ids, err := m.loadedThreadIDs()
	if err != nil {
		return nil, err
	}
	sessions := make([]protocol.Session, 0, len(ids))
	for _, id := range ids {
		value, err := m.rpc.Request("thread/read", map[string]any{"threadId": id, "includeTurns": false})
		if err != nil {
			continue
		}
		var response struct {
			Thread metadataThread `json:"thread"`
		}
		if err := decodeMetadata(value, &response); err != nil || response.Thread.ID != id {
			continue
		}
		row := response.Thread.liveSession()
		row.Draft = EmptyThread(m.rpc, id, (*string)(response.Thread.Preview), row.Status.Value)
		sessions = append(sessions, row)
	}
	return sessions, nil
}

// loadedThreadIDs walks the bounded loaded-thread catalog. Every page must carry
// an array of distinct string identities and must advance a string cursor.
func (m *NativeMetadata) loadedThreadIDs() ([]string, error) {
	ids := make([]string, 0)
	seen := make(map[string]struct{})
	cursors := make(map[string]struct{})
	var cursor *string
	for page := 0; ; page++ {
		if page == maxLoadedPages {
			return nil, errors.New("Loaded native catalog did not end")
		}
		params := map[string]any{"limit": 100}
		if cursor != nil {
			params["cursor"] = *cursor
		}
		value, err := m.rpc.Request("thread/loaded/list", params)
		if err != nil {
			return nil, err
		}
		var response struct {
			Data       []string `json:"data"`
			NextCursor *string  `json:"nextCursor"`
		}
		if err := decodeMetadata(value, &response); err != nil || response.Data == nil {
			return nil, errors.New("Invalid native loaded catalog")
		}
		for _, id := range response.Data {
			if _, duplicate := seen[id]; duplicate || id == "" {
				return nil, errors.New("Invalid native loaded catalog")
			}
			if len(ids) == maxLoadedThreads {
				return ids, nil
			}
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
		if response.NextCursor == nil || *response.NextCursor == "" {
			return ids, nil
		}
		if _, repeated := cursors[*response.NextCursor]; repeated {
			return nil, errors.New("Loaded native catalog did not advance")
		}
		cursors[*response.NextCursor] = struct{}{}
		next := *response.NextCursor
		cursor = &next
	}
}

// ThreadRuntime reads the live presentation of one native thread. It never
// resumes or materializes a turn, so a thread that has not accepted its first
// message still answers with its identity and status.
func (m *NativeMetadata) ThreadRuntime(id string) (*protocol.Runtime, error) {
	value, err := m.rpc.Request("thread/read", map[string]any{"threadId": id, "includeTurns": false})
	if err != nil {
		return nil, err
	}
	fields, _ := nativejson.Fields(value)
	thread, ok := nativejson.Fields(fields["thread"])
	if !ok || nativejson.Text(thread["id"]) != id {
		return nil, errors.New("Native task identity mismatch")
	}
	status, _ := nativejson.Fields(thread["status"])
	if _, ok := status["type"].(string); !ok {
		return nil, errors.New("Native task status is unavailable")
	}
	return historyRuntime(thread, nil), nil
}

// liveSession is one loaded thread as a catalog row. A thread with neither a
// name nor a preview keeps an empty title: a loaded thread can be a brand new
// conversation, and its identity is not a title.
func (thread metadataThread) liveSession() protocol.Session {
	var title protocol.Text
	if thread.Name != nil {
		title = *thread.Name
	}
	if title == "" && thread.Preview != nil {
		title = *thread.Preview
	}
	var status *string
	if thread.Status != nil {
		status = thread.Status.Type
	}
	cwd := ""
	if thread.Cwd != nil {
		cwd = *thread.Cwd
	}
	return protocol.Session{ID: thread.ID, Title: title, Cwd: cwd, UpdatedAt: thread.UpdatedAt, Status: protocol.Known(status)}
}

func (m *NativeMetadata) PrepareShutdown() error {
	m.mu.Lock()
	if m.draining {
		m.mu.Unlock()
		return metadataClosing()
	}
	m.draining = true
	if m.writes > 0 {
		m.draining = false
		m.mu.Unlock()
		return &RpcError{Message: "An auxiliary operation is still running", Code: f64(-32600)}
	}
	m.mu.Unlock()
	_, err := VerifyHostIdle(m.rpc)
	if err != nil {
		m.mu.Lock()
		m.draining = false
		m.mu.Unlock()
	}
	return err
}
