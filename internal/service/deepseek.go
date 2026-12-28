package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"

	"github.com/newo-ether/filo/internal/protocol"
)

// The app and web interface publish a single Harness store. The older
// live-only source remains restricted when reading a previous installation.
type harnessProvider struct {
	sessionAPI
	pool *bridgePool
}

func openHarness(_ string) snapshotProvider {
	return &harnessProvider{pool: localPool("deepseek-harness")}
}
func (p *harnessProvider) liveOnly() bool {
	return p.pool != nil && p.pool.source == "deepseek-harness"
}
func openHarnessDesktop(_ string) snapshotProvider {
	old := newLocalReader("deepseek-desktop")
	if old.configured() {
		return &harnessProvider{sessionAPI: old}
	}
	return &harnessProvider{pool: localPool("deepseek-desktop")}
}

func (p *harnessProvider) rpc(ctx context.Context, method string, args any, out any) error {
	if p.pool != nil {
		return sourceUnsupported()
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	id := hex.EncodeToString(nonce[:])
	// Typert matches formal parameter names, including the leading underscore
	// on the empty list request. An unwrapped argument object is rejected.
	field := "request"
	if method == "session/list" {
		field = "_request"
	}
	input := map[string]any{"type": "client-request", "rpcId": id, "method": method, "payload": map[string]any{"args": map[string]any{field: args}}}
	var reply struct {
		Type, RpcID string
		Result      struct {
			OK    bool
			Value json.RawMessage
		}
	}
	if err := p.request(ctx, method, input, &reply); err != nil {
		return err
	}
	if reply.Type != "server-response" || reply.RpcID != id || !reply.Result.OK || json.Unmarshal(reply.Result.Value, out) != nil {
		return errors.New("Invalid or refused Harness session response")
	}
	return nil
}

type harnessSession struct {
	SessionID, ParentSessionID, Cwd            string
	UpdatedAt                                  int64
	Projections                                struct{ Values harnessValues }
	Running, AgentAvailable, Compacting, Blank bool
	Queue                                      []harnessMessage
	Question                                   *harnessQuestion
	host                                       nativeHost
	ambiguous                                  bool
}

func (p *harnessProvider) Scope(ctx context.Context) (string, error) {
	if p.pool != nil {
		_, scope, err := p.pool.hosts(ctx)
		return scope, err
	}
	return p.discover(ctx, func(ctx context.Context) error {
		var probe struct{ Items []json.RawMessage }
		if err := p.rpc(ctx, "session/list", struct{}{}, &probe); err != nil {
			return err
		}
		if probe.Items == nil {
			return sourceUnsupported()
		}
		return nil
	})
}

func (p *harnessProvider) Catalog(ctx context.Context, cursor string) (protocol.SessionPage, error) {
	var page protocol.SessionPage
	items, err := p.rows(ctx)
	if err != nil {
		return page, err
	}
	return harnessCatalog(items, cursor)
}

func harnessCatalog(items []harnessSession, cursor string) (protocol.SessionPage, error) {
	var page protocol.SessionPage
	from := 0
	if cursor != "" {
		for from < len(items) && items[from].SessionID != cursor {
			from++
		}
		if from == len(items) {
			return page, sourceAccessChanged()
		}
	}
	page.Sessions = []protocol.Session{}
	parents := make(map[string]bool)
	for _, item := range items {
		if item.ParentSessionID != "" {
			parents[item.ParentSessionID] = true
		}
	}
	for _, item := range items[from:] {
		if item.Blank && !item.Running && !item.Compacting && len(item.Queue) == 0 && item.Question == nil && !parents[item.SessionID] {
			continue
		}
		if !validSessionRef(item.SessionID) {
			return protocol.SessionPage{}, sourceUnsupported()
		}
		if len(page.Sessions) == 50 {
			page.NextCursor = &item.SessionID
			break
		}
		page.Sessions = append(page.Sessions, item.session())
		if item.Running {
			status := "active"
			v := protocol.SessionStatus{ID: item.SessionID, Status: &status}
			if item.Question != nil {
				v.RequestID = item.Question.ID
				v.Approval = item.Question.Approval
			}
			page.Statuses = append(page.Statuses, v)
		}
	}
	return page, nil
}

type harnessModel struct {
	Provider, Model, ReasoningEffort string
}

func (m harnessModel) key() string {
	if m.Provider == "" || m.Model == "" {
		return ""
	}
	return m.Provider + "/" + m.Model
}

type harnessValues struct {
	Title          string
	ModelSelection struct{ Next, LastUsed harnessModel }
	Permissions    struct{ CurrentValue string }
}

func (v harnessValues) model() harnessModel {
	if v.ModelSelection.Next.key() != "" {
		return v.ModelSelection.Next
	}
	return v.ModelSelection.LastUsed
}

type harnessMessage struct {
	ID, Role, ToolCallID string
	Content              []textPart
	IsError              bool
	Source               struct{ Kind, RPCID string }
}
type harnessQuestion struct {
	ID, Detail, CallID, ToolName string
	Approval                     bool
	Questions                    []protocol.QuestionItem
}

func (row harnessSession) session() protocol.Session {
	title := row.Projections.Values.Title
	if title == "" {
		title = row.SessionID
	}
	return protocol.Session{ID: row.SessionID, Title: protocol.Text(title), Cwd: row.Cwd, ParentID: row.ParentSessionID, UpdatedAt: nativeSeconds(row.UpdatedAt)}
}

// Prefer the owner already running this conversation. Never guess between
// independent stores or write through a cold copy of a live agent.
func (p *harnessProvider) rows(ctx context.Context) ([]harnessSession, error) {
	var hosts []nativeHost
	if p.pool != nil {
		live, _, err := p.pool.hosts(ctx)
		if err != nil {
			return nil, err
		}
		hosts = live
	} else {
		hosts = []nativeHost{{}}
	}
	byID := make(map[string]harnessSession)
	for _, h := range hosts {
		var data struct{ Items []harnessSession }
		var err error
		if p.pool == nil {
			err = p.rpc(ctx, "session/list", struct{}{}, &data)
		} else {
			err = h.call(ctx, "session/list", struct{}{}, &data)
		}
		if err != nil {
			return nil, err
		}
		if data.Items == nil {
			return nil, sourceUnsupported()
		}
		for _, row := range data.Items {
			if p.liveOnly() && !row.AgentAvailable {
				continue
			}
			row.host = h
			prev, ok := byID[row.SessionID]
			if ok {
				if prev.host.storeID != h.storeID || prev.Running && row.Running || prev.ambiguous {
					prev.ambiguous = true
					byID[row.SessionID] = prev
					continue
				}
				if prev.Running || !row.Running && (prev.AgentAvailable || !row.AgentAvailable) {
					continue
				}
			}
			byID[row.SessionID] = row
		}
	}
	result := make([]harnessSession, 0, len(byID))
	for _, row := range byID {
		if !row.ambiguous {
			result = append(result, row)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		a, b := result[i], result[j]
		if a.UpdatedAt == b.UpdatedAt {
			return a.SessionID < b.SessionID
		}
		return a.UpdatedAt > b.UpdatedAt
	})
	return result, nil
}
func (p *harnessProvider) lookup(ctx context.Context, id string, write bool) (harnessSession, error) {
	if !validSessionRef(id) || p.pool == nil {
		return harnessSession{}, sourceUnsupported()
	}
	rows, err := p.rows(ctx)
	if err != nil {
		return harnessSession{}, err
	}
	for _, row := range rows {
		if row.SessionID == id {
			if write && row.ParentSessionID != "" {
				return harnessSession{}, sourceUnsupported()
			}
			return row, nil
		}
	}
	return harnessSession{}, protocol.ErrSessionGone
}
