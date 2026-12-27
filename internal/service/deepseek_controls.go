package service

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/newo-ether/filo/internal/protocol"
)

func liveHarnessCapabilities() protocol.AdapterCapabilities {
	c := harnessCapabilities()
	c.Create = false
	return c
}
func harnessCapabilities() protocol.AdapterCapabilities {
	c := snapshotCapabilities()
	c.Uploads = true
	c.IdleSend, c.Stop, c.Create, c.Models, c.Rename = true, true, true, true, true
	c.ActiveSend = "native-steer"
	c.Settings = []string{"model", "effort"}
	c.Controls = &protocol.SessionControls{Compact: true, Permission: true, Answer: true}
	return c
}
func (p *harnessProvider) capabilities() protocol.AdapterCapabilities {
	if p.pool == nil {
		return snapshotCapabilities()
	}
	if p.liveOnly() {
		return liveHarnessCapabilities()
	}
	return harnessCapabilities()
}

func (p *harnessProvider) defaultHost(ctx context.Context) (nativeHost, error) {
	if p.pool == nil {
		return nativeHost{}, sourceUnsupported()
	}
	hosts, _, err := p.pool.hosts(ctx)
	if err != nil {
		return nativeHost{}, err
	}
	for _, h := range hosts[1:] {
		if h.storeID != hosts[0].storeID {
			return nativeHost{}, sourceUnsupported()
		}
	}
	return hosts[0], nil
}
func (p *harnessProvider) Models(ctx context.Context) ([]protocol.Model, error) {
	h, err := p.defaultHost(ctx)
	if err != nil {
		return nil, err
	}
	return harnessModels(ctx, h)
}
func harnessModels(ctx context.Context, h nativeHost) ([]protocol.Model, error) {
	var data harnessModelCatalog
	if err := h.call(ctx, "models/catalog", nil, &data); err != nil {
		return nil, err
	}
	return data.models()
}

type harnessModelCatalog struct {
	Default harnessModel
	Groups  []struct {
		ID     string
		Models []struct {
			ID, Name  string
			Reasoning struct {
				DefaultEffort string
				Efforts       []struct{ ID string }
			}
		}
	}
}

func (data harnessModelCatalog) models() ([]protocol.Model, error) {
	models := []protocol.Model{}
	for _, g := range data.Groups {
		for _, m := range g.Models {
			if g.ID == "" || m.ID == "" {
				continue
			}
			item := protocol.Model{ID: g.ID + "/" + m.ID, Name: protocol.Text(m.Name), ReasoningEfforts: []string{}}
			if item.Name == "" {
				item.Name = protocol.Text(m.ID)
			}
			for _, e := range m.Reasoning.Efforts {
				if e.ID != "" {
					item.ReasoningEfforts = append(item.ReasoningEfforts, e.ID)
				}
			}
			item.IsDefault = item.ID == data.Default.key()
			effort := m.Reasoning.DefaultEffort
			if item.IsDefault && data.Default.ReasoningEffort != "" && slices.Contains(item.ReasoningEfforts, data.Default.ReasoningEffort) {
				effort = data.Default.ReasoningEffort
			}
			if effort != "" && slices.Contains(item.ReasoningEfforts, effort) {
				item.DefaultReasoningEffort = protocol.Known(&effort)
			}
			models = append(models, item)
		}
	}
	if len(models) == 0 {
		return nil, sourceUnsupported()
	}
	return models, nil
}

func (p *harnessProvider) UpdateSettings(ctx context.Context, id string, s protocol.SessionSettings) error {
	row, err := p.lookup(ctx, id, true)
	if err != nil {
		return err
	}
	return row.selectModel(ctx, s)
}
func (row harnessSession) selectModel(ctx context.Context, s protocol.SessionSettings) error {
	if s.ServiceTier.Known {
		return sourceUnsupported()
	}
	ref := row.Projections.Values.model()
	if s.Model.Known && s.Model.Value != ref.key() {
		provider, model, ok := strings.Cut(s.Model.Value, "/")
		if !ok || provider == "" || model == "" {
			return sourceUnsupported()
		}
		ref = harnessModel{Provider: provider, Model: model}
	}
	if s.Effort.Known {
		ref.ReasoningEffort = s.Effort.Value
	}
	models, err := harnessModels(ctx, row.host)
	if err != nil {
		return err
	}
	if !supportsSelection(models, ref.key(), ref.ReasoningEffort) {
		return sourceUnsupported()
	}
	args := map[string]string{"sessionId": row.SessionID, "provider": ref.Provider, "model": ref.Model}
	if ref.ReasoningEffort != "" {
		args["reasoningEffort"] = ref.ReasoningEffort
	}
	var reply struct{ Selected harnessModel }
	if err := row.host.call(ctx, "session/selectModel", args, &reply); err != nil {
		return err
	}
	if reply.Selected != ref {
		return sourceAccessChanged()
	}
	return nil
}
func (p *harnessProvider) Rename(ctx context.Context, id, title string) (protocol.Session, error) {
	row, err := p.lookup(ctx, id, true)
	if err != nil {
		return protocol.Session{}, err
	}
	var out struct{ Title string }
	if err = row.host.call(ctx, "session/rename", map[string]string{"sessionId": id, "title": title}, &out); err != nil {
		return protocol.Session{}, err
	}
	if out.Title == "" {
		return protocol.Session{}, sourceAccessChanged()
	}
	row.Projections.Values.Title = out.Title
	return row.session(), nil
}
func (row harnessSession) accepted(ctx context.Context, op string, args map[string]any) error {
	args["sessionId"] = row.SessionID
	var reply struct{ Accepted bool }
	if err := row.host.call(ctx, op, args, &reply); err != nil {
		return err
	}
	if !reply.Accepted {
		return activeTurnChanged()
	}
	return nil
}
func (p *harnessProvider) Stop(ctx context.Context, id, turn string) error {
	row, err := p.lookup(ctx, id, true)
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(turn)
	if err != nil || n < 1 || !row.Running {
		return activeTurnChanged()
	}
	return row.accepted(ctx, "session/cancel", map[string]any{"turn": n})
}
func (p *harnessProvider) DesktopControl(ctx context.Context, id, action string, input map[string]any) error {
	row, err := p.lookup(ctx, id, true)
	if err != nil {
		return err
	}
	switch action {
	case "permission":
		mode, _ := input["mode"].(string)
		return row.permission(ctx, mode)
	case "compact":
		if row.Running || row.Compacting {
			return activeTurnChanged()
		}
		return row.accepted(ctx, "compact", map[string]any{})
	}
	return sourceUnsupported()
}
func (row harnessSession) permission(ctx context.Context, mode string) error {
	preset := harnessPreset(mode)
	if preset == "" || !row.host.supportsPermission(mode) {
		return sourceUnsupported()
	}
	return row.accepted(ctx, "permission", map[string]any{"preset": preset})
}
func (p *harnessProvider) Answer(ctx context.Context, id string, input map[string]any) error {
	row, err := p.lookup(ctx, id, true)
	if err != nil {
		return err
	}
	if row.Question == nil || !row.Running {
		return activeTurnChanged()
	}
	page, err := p.Page(ctx, id, "")
	if err != nil {
		return err
	}
	if page.Runtime == nil || page.Runtime.Question == nil || row.Question.ID != page.Runtime.Question.ID {
		return activeTurnChanged()
	}
	answers, err := parseNativeAnswers(input, page.Runtime.Question)
	if err != nil {
		return err
	}
	return row.accepted(ctx, "answer", map[string]any{"id": row.Question.ID, "answers": answers})
}

func (p *harnessProvider) Send(ctx context.Context, id, text, client string) (protocol.SendReceipt, error) {
	row, err := p.lookup(ctx, id, true)
	if err != nil {
		return protocol.SendReceipt{}, err
	}
	return row.prompt(ctx, text, client)
}
func (row harnessSession) prompt(ctx context.Context, text, client string) (protocol.SendReceipt, error) {
	if !uuidPattern.MatchString(client) {
		return protocol.SendReceipt{}, sourceUnsupported()
	}
	mode := "queue"
	if row.Running {
		mode = "steer"
	}
	args := map[string]any{"requestId": client, "mode": mode, "content": []map[string]string{{"type": "text", "text": text}}}
	if err := row.accepted(ctx, "session/prompt", args); err != nil {
		return protocol.SendReceipt{}, err
	}
	// The RPC acknowledges submission. The numeric turn only exists in the
	// native event stream, correlated by Source.RPCID.
	return protocol.SendReceipt{ClientID: client, Kind: "submitted_observed", State: "submitted"}, nil
}
func (p *harnessProvider) Create(ctx context.Context, text, client string, s protocol.SessionSettings) (protocol.Session, protocol.SendReceipt, error) {
	var empty protocol.Session
	var receipt protocol.SendReceipt
	if !uuidPattern.MatchString(client) || s.ServiceTier.Known {
		return empty, receipt, sourceUnsupported()
	}
	h, err := p.defaultHost(ctx)
	if err != nil {
		return empty, receipt, err
	}
	if mode := initialPermission(ctx); mode != "" && !h.supportsPermission(mode) {
		return empty, receipt, sourceUnsupported()
	}
	var out struct{ SessionID string }
	if err = h.call(ctx, "session/create", struct{}{}, &out); err != nil {
		return empty, receipt, err
	}
	if !validSessionRef(out.SessionID) {
		return empty, receipt, sourceAccessChanged()
	}
	row := harnessSession{SessionID: out.SessionID, host: h}
	if s.Model.Known || s.Effort.Known {
		if err = row.selectModel(ctx, s); err != nil {
			return empty, receipt, err
		}
	}
	if mode := initialPermission(ctx); mode != "" {
		if err = row.permission(ctx, mode); err != nil {
			return empty, receipt, err
		}
	}
	receipt, err = row.prompt(ctx, text, client)
	return row.session(), receipt, err
}
