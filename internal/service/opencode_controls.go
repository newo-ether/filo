package service

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

func openCodeCapabilities() protocol.AdapterCapabilities {
	c := snapshotCapabilities()
	c.Uploads = true
	c.IdleSend, c.Create, c.Stop, c.Rename, c.Models, c.Archive = true, true, true, true, true, true
	c.ActiveSend = "native-steer"
	c.Settings = []string{"model", "effort"}
	c.Controls = &protocol.SessionControls{Compact: true, Answer: true, Restore: true}
	return c
}
func terminalCapabilities() protocol.AdapterCapabilities {
	c := openCodeCapabilities()
	c.Create, c.Archive, c.Controls.Restore = false, false, false
	return c
}

type openCodeWriter interface {
	do(ctx context.Context, method, path string, input, out any) error
}

func (p *openCodeProvider) native() bool {
	_, ok := p.sessionAPI.(openCodeWriter)
	return ok
}
func (p *openCodeProvider) capabilities() protocol.AdapterCapabilities {
	if !p.native() {
		return snapshotCapabilities()
	}
	if _, ok := p.sessionAPI.(*terminalService); ok {
		return terminalCapabilities()
	}
	return openCodeCapabilities()
}
func (s openCodeSession) session() protocol.Session {
	title := s.Title
	if title == "" {
		title = s.ID
	}
	return protocol.Session{ID: s.ID, ParentID: s.ParentID, Title: protocol.Text(title), Cwd: s.directory(), UpdatedAt: nativeSeconds(s.Time.Updated)}
}
func (s openCodeSession) activeTurn() string {
	if s.Time.Busy <= s.Time.Idle {
		return ""
	}
	return providerIdentity(s.ID, strconv.FormatInt(s.Time.Busy, 10))
}
func (p *openCodeProvider) session(ctx context.Context, id string) (openCodeSession, error) {
	var result struct{ Data openCodeSession }
	if !validSessionRef(id) {
		return result.Data, sourceUnsupported()
	}
	if err := p.request(ctx, "session/"+url.PathEscape(id), nil, &result); err != nil {
		return result.Data, err
	}
	if result.Data.ID != id {
		return openCodeSession{}, sourceAccessChanged()
	}
	return result.Data, nil
}

type codeModelRef struct {
	ProviderID string `json:"providerID"`
	ID         string `json:"id"`
	Variant    string `json:"variant,omitempty"`
}

func (m codeModelRef) key() string {
	if m.ProviderID == "" || m.ID == "" {
		return ""
	}
	return m.ProviderID + "/" + m.ID
}

type codeModel struct {
	ID, ProviderID, Name, Type, Status string
	Enabled                            bool
	Variants                           []struct{ ID string }
	Limit                              struct{ Context int }
}

func (p *openCodeProvider) Models(ctx context.Context) ([]protocol.Model, error) {
	models, err := p.availableModels(ctx)
	if err != nil || len(models) > 0 {
		return models, err
	}
	// The session can already be visible while the native provider catalog
	// is being rebuilt. Recheck the read once, never a model change.
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(200 * time.Millisecond):
		return p.availableModels(ctx)
	}
}

func (p *openCodeProvider) availableModels(ctx context.Context) ([]protocol.Model, error) {
	var result struct{ Data []codeModel }
	if err := p.request(ctx, "model", nil, &result); err != nil {
		return nil, err
	}
	models := []protocol.Model{}
	for _, m := range result.Data {
		if !m.Enabled || m.Type != "" && m.Type != "chat" || m.Status == "deprecated" || m.ProviderID == "" || m.ID == "" {
			continue
		}
		model := protocol.Model{ID: m.ProviderID + "/" + m.ID, Name: protocol.Text(m.Name), ReasoningEfforts: []string{}}
		for _, v := range m.Variants {
			if v.ID != "" {
				model.ReasoningEfforts = append(model.ReasoningEfforts, v.ID)
			}
		}
		models = append(models, model)
	}
	return models, nil
}
func (p *openCodeProvider) selectRef(ctx context.Context, current codeModelRef, s protocol.SessionSettings) (codeModelRef, error) {
	if s.ServiceTier.Known {
		return current, sourceUnsupported()
	}
	if s.Model.Known && s.Model.Value != current.key() {
		provider, id, ok := strings.Cut(s.Model.Value, "/")
		if !ok || provider == "" || id == "" {
			return current, sourceUnsupported()
		}
		current = codeModelRef{ProviderID: provider, ID: id}
	}
	if s.Effort.Known {
		current.Variant = s.Effort.Value
	}
	models, err := p.Models(ctx)
	if err != nil {
		return current, err
	}
	variant := current.Variant
	if variant == "default" {
		variant = ""
	}
	if supportsSelection(models, current.key(), variant) {
		return current, nil
	}
	return current, sourceUnsupported()
}
func (p *openCodeProvider) UpdateSettings(ctx context.Context, id string, s protocol.SessionSettings) error {
	row, err := p.session(ctx, id)
	if err != nil {
		return err
	}
	ref, err := p.selectRef(ctx, row.Model, s)
	if err != nil {
		return err
	}
	if err = p.request(ctx, "session/"+url.PathEscape(id)+"/model", map[string]any{"model": ref}, nil); err != nil {
		return err
	}
	updated, err := p.session(ctx, id)
	if err != nil {
		return err
	}
	if updated.Model.key() != ref.key() || ref.Variant != "" && updated.Model.Variant != ref.Variant {
		return errors.New("OpenCode did not confirm model selection")
	}
	return nil
}

func (p *openCodeProvider) Send(ctx context.Context, id, text, client string) (protocol.SendReceipt, error) {
	var receipt protocol.SendReceipt
	row, err := p.session(ctx, id)
	if err != nil {
		return receipt, err
	}
	if row.Time.Archived != 0 || !uuidPattern.MatchString(client) {
		return receipt, sourceUnsupported()
	}
	delivery := "queue"
	if row.activeTurn() != "" {
		delivery = "steer"
	}
	input := map[string]any{"text": text, "delivery": delivery, "metadata": map[string]string{"filoClientID": client}}
	var resp struct{ Data codeInbox }
	if err = p.request(ctx, "session/"+url.PathEscape(id)+"/prompt", input, &resp); err != nil {
		return receipt, err
	}
	if resp.Data.SessionID != id || resp.Data.Type != "user" || resp.Data.ID == "" || resp.Data.Payload.Text != text {
		return receipt, errors.New("OpenCode did not confirm input")
	}
	// The returned inbox receipt is not the active conversation turn.
	return protocol.SendReceipt{ClientID: client, Kind: "submitted_observed", State: "submitted", MessageID: resp.Data.ID}, nil
}

func (p *openCodeProvider) Create(ctx context.Context, text, client string, s protocol.SessionSettings) (protocol.Session, protocol.SendReceipt, error) {
	var result struct{ Data openCodeSession }
	var receipt protocol.SendReceipt
	var empty protocol.Session
	args := map[string]any{}
	if !uuidPattern.MatchString(client) {
		return empty, receipt, sourceUnsupported()
	}
	if s.Model.Known || s.Effort.Known || s.ServiceTier.Known {
		ref, err := p.selectRef(ctx, codeModelRef{}, s)
		if err != nil {
			return empty, receipt, err
		}
		args["model"] = ref
	}
	if err := p.request(ctx, "session", args, &result); err != nil {
		return empty, receipt, err
	}
	if !validSessionRef(result.Data.ID) {
		return empty, receipt, sourceAccessChanged()
	}
	receipt, err := p.Send(ctx, result.Data.ID, text, client)
	return result.Data.session(), receipt, err
}

func (p *openCodeProvider) Stop(ctx context.Context, id, turn string) error {
	row, err := p.session(ctx, id)
	if err != nil {
		return err
	}
	if turn == "" || row.activeTurn() != turn {
		return activeTurnChanged()
	}
	var result struct{ Interrupted bool }
	native, ok := p.sessionAPI.(openCodeWriter)
	if !ok {
		return sourceUnsupported()
	}
	err = native.do(ctx, http.MethodPost, "session/"+url.PathEscape(id)+"/interrupt", nil, &result)
	if err != nil {
		return err
	}
	if !result.Interrupted {
		return activeTurnChanged()
	}
	return nil
}
func (p *openCodeProvider) DesktopControl(ctx context.Context, id, action string, input map[string]any) error {
	if action != "compact" || len(input) != 0 {
		return sourceUnsupported()
	}
	row, err := p.session(ctx, id)
	if err != nil {
		return err
	}
	if row.activeTurn() != "" {
		return activeTurnChanged()
	}
	var result struct{ Data codeInbox }
	if err = p.request(ctx, "session/"+url.PathEscape(id)+"/compact", map[string]any{}, &result); err != nil {
		return err
	}
	if result.Data.SessionID != id || result.Data.Type != "compaction" || result.Data.ID == "" {
		return sourceUnsupported()
	}
	return nil
}
func (p *openCodeProvider) patch(ctx context.Context, id string, patch map[string]any) (openCodeSession, error) {
	native, ok := p.sessionAPI.(openCodeWriter)
	if !ok || !validSessionRef(id) {
		return openCodeSession{}, sourceUnsupported()
	}
	if err := native.do(ctx, http.MethodPatch, "session/"+url.PathEscape(id), patch, nil); err != nil {
		return openCodeSession{}, err
	}
	return p.session(ctx, id)
}
func (p *openCodeProvider) Rename(ctx context.Context, id, title string) (protocol.Session, error) {
	row, err := p.patch(ctx, id, map[string]any{"title": title})
	if err == nil && row.Title != title {
		err = sourceAccessChanged()
	}
	return row.session(), err
}
func (p *openCodeProvider) setArchived(ctx context.Context, id string, archived bool) (string, error) {
	row, err := p.patch(ctx, id, map[string]any{"archived": archived})
	if err == nil && (row.Time.Archived > 0) != archived {
		err = sourceAccessChanged()
	}
	return row.directory(), err
}
func (p *openCodeProvider) Archive(ctx context.Context, id string) (string, error) {
	return p.setArchived(ctx, id, true)
}
func (p *openCodeProvider) Unarchive(ctx context.Context, id string) (string, error) {
	return p.setArchived(ctx, id, false)
}
