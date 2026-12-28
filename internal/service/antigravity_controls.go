package service

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

type gravityModelAlias struct{ Model string }
type gravityModelData struct {
	ClientModelConfigs         []gravityModelConfig
	DefaultOverrideModelConfig struct{ ModelOrAlias gravityModelAlias }
}

func (h gravityHost) models(ctx context.Context) (gravityModelData, error) {
	var data gravityModelData
	err := h.call(ctx, "GetCascadeModelConfigData", struct{}{}, &data)
	return data, err
}
func (d gravityModelData) alias(id string) string {
	for _, m := range d.ClientModelConfigs {
		if id != "" && id == m.ModelID {
			return m.ModelOrAlias.Model
		}
	}
	return ""
}
func (p *gravityProvider) Models(ctx context.Context) ([]protocol.Model, error) {
	d, err := p.directory(ctx)
	if err != nil {
		return nil, err
	}
	if len(d.hosts) == 0 {
		return nil, sourceUnsupported()
	}
	var catalogs []gravityModelData
	for _, host := range d.hosts {
		data, err := host.models(ctx)
		if err != nil {
			return nil, err
		}
		catalogs = append(catalogs, data)
	}
	sharedCatalog := catalogs[0]
	sharedCatalog.ClientModelConfigs = nil
shared:
	for _, m := range catalogs[0].ClientModelConfigs {
		if m.ModelID == "" || m.Label == "" || m.ModelOrAlias.Model == "" {
			continue
		}
		for _, c := range catalogs[1:] {
			if c.alias(m.ModelID) == "" {
				continue shared
			}
		}
		sharedCatalog.ClientModelConfigs = append(sharedCatalog.ClientModelConfigs, m)
	}
	models := sharedCatalog.catalog()
	if len(models) == 0 {
		return nil, sourceUnsupported()
	}
	return models, nil
}
func (r gravityRow) key() string { return providerIdentity(r.host.identity, r.id, r.TrajectoryID) }
func (p *gravityProvider) selection(r gravityRow) (protocol.SettingsChange, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	result, ok := p.selections[r.key()]
	return result, ok
}

// The native hub selects a model on the next user input. Never replace the
// user's account preferences or change the other terminal's defaults.
func (p *gravityProvider) UpdateSettings(ctx context.Context, id string, s protocol.SessionSettings) error {
	if (!s.Model.Known && !s.Effort.Known) || s.ServiceTier.Known {
		return sourceUnsupported()
	}
	r, err := p.lookup(ctx, id)
	if err != nil {
		return err
	}
	data, err := r.host.models(ctx)
	if err != nil {
		return err
	}
	current := ""
	if !s.Model.Known {
		if pending, ok := p.selection(r); ok {
			s.Model = pending.Requested.Model
		} else {
			cfg, err := r.previousConfig(ctx)
			if err != nil {
				return err
			}
			current = gravityPlanModel(cfg)
		}
	}
	chosen, ok := data.choose(s, current)
	if !ok {
		return sourceUnsupported()
	}
	s = chosen.settings()
	nonce, err := randomUUID()
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, exists := p.selections[r.key()]; !exists && len(p.selections) >= 1024 {
		return sourceUnsupported()
	}
	p.selections[r.key()] = protocol.SettingsChange{ID: nonce, State: "pending", Requested: s}
	return nil
}

type gravityInteraction struct {
	Permission *struct {
		Resource  struct{ Action, Target string }
		ShellName string
	}
}

func (r gravityRow) pending(steps []gravityStep) (*protocol.Question, gravityStep) {
	for i := len(steps) - 1; i >= 0; i-- {
		s := steps[i]
		if s.UserInput != nil {
			break
		}
		if s.Status != "CORTEX_STEP_STATUS_WAITING" || s.RequestedInteraction == nil || s.RequestedInteraction.Permission == nil {
			continue
		}
		ref := s.Metadata.SourceTrajectoryStepInfo
		if ref.CascadeID != r.id || ref.TrajectoryID != r.TrajectoryID || ref.StepIndex != r.StepCount-len(steps)+i || s.Metadata.ExecutionID == "" || s.Metadata.ToolCall.ID == "" {
			continue
		}
		permission := s.RequestedInteraction.Permission
		res := permission.Resource
		if res.Target == "" {
			continue
		}
		kind, summary := "commandExecution", res.Target
		switch res.Action {
		case "command":
			var args struct{ CommandLine string }
			tool := s.Metadata.ToolCall
			if tool.Name != "run_command" || json.Unmarshal([]byte(tool.ArgumentsJSON), &args) != nil || args.CommandLine != res.Target || (s.RunCommand != nil && s.RunCommand.CommandLine != res.Target) {
				continue
			}
		case "read", "write", "edit", "delete", "write_file", "read_file", "edit_file", "delete_file", "view_file", "list_dir":
			kind, summary = "fileChange", res.Action+"\n"+res.Target
			var file struct{ Path, Content, TargetFile string }
			if json.Unmarshal([]byte(s.Metadata.ToolCall.ArgumentsJSON), &file) != nil ||
				(file.Path != "" && file.Path != res.Target) || (file.TargetFile != "" && file.TargetFile != res.Target) {
				continue
			}
			if res.Action == "write_file" && file.Content != "" && len(file.Content) <= 16000 {
				summary += "\n\n" + file.Content
			}
		default:
			continue
		}
		key := providerIdentity(r.key(), s.Metadata.ExecutionID, s.Metadata.ToolCall.ID, strconv.Itoa(ref.StepIndex), permission.ShellName, res.Action, res.Target, s.Metadata.ToolCall.ArgumentsJSON)
		q := nativeApproval(key, s.turn(r), kind, summary)
		if q != nil {
			q.ApprovalTool = s.approvalPreview(res.Action, res.Target)
		}
		return q, s
	}
	return nil, gravityStep{}
}

// A permission can wait behind other parallel tools. Read the same bounded
// tail and bind to the same request in a chat, a status poll and a notification.
func (r gravityRow) activeRequest(steps []gravityStep) (*string, *protocol.Question) {
	if !r.active() || len(steps) == 0 || r.observer != nil {
		return nil, nil
	}
	if q, _ := r.pending(steps); q != nil {
		return &q.TurnID, q
	}
	turn := steps[len(steps)-1].turn(r)
	return &turn, nil
}

func (r gravityRow) liveStatus(ctx context.Context) (protocol.SessionStatus, error) {
	status := nativeStatus(r.id, r.active())
	if r.observer != nil || !r.active() || r.StepCount == 0 {
		return status, nil
	}
	steps, err := r.activeSteps(ctx)
	if err != nil {
		return protocol.SessionStatus{}, err
	}
	turn, q := r.activeRequest(steps)
	status.ActiveTurnID = turn
	if q != nil {
		status.RequestID, status.Approval = q.ID, q.Approval != ""
	}
	return status, nil
}

func (r gravityRow) activeSteps(ctx context.Context) ([]gravityStep, error) {
	return r.steps(ctx, max(0, r.StepCount-gravityPageSize), r.StepCount)
}

func (p *gravityProvider) running(ctx context.Context, id string) (gravityRow, []gravityStep, error) {
	r, err := p.lookup(ctx, id)
	if err != nil {
		return r, nil, err
	}
	if !r.active() || r.StepCount == 0 {
		return r, nil, activeTurnChanged()
	}
	steps, err := r.activeSteps(ctx)
	return r, steps, err
}
func (p *gravityProvider) Answer(ctx context.Context, id string, input map[string]any) error {
	r, steps, err := p.running(ctx, id)
	if err != nil {
		return err
	}
	question, s := r.pending(steps)
	answers, err := parseNativeAnswers(input, question)
	if err != nil {
		return err
	}
	choice := answers["decision"]
	if len(choice) != 1 || (choice[0] != "allow-once" && choice[0] != "deny") {
		return sourceUnsupported()
	}
	ref := s.Metadata.SourceTrajectoryStepInfo
	response := map[string]any{"trajectoryId": ref.TrajectoryID, "stepIndex": ref.StepIndex,
		"permission": map[string]any{"allow": choice[0] == "allow-once", "persistGrants": struct{}{}}}
	if !p.owns(r.host, r.id) {
		return sourceAccessChanged()
	}
	return r.host.call(ctx, "HandleCascadeUserInteraction", map[string]any{"cascadeId": r.id, "interaction": response}, &struct{}{})
}
func (p *gravityProvider) Stop(ctx context.Context, id, turn string) error {
	r, steps, err := p.running(ctx, id)
	if err != nil {
		return err
	}
	if steps[len(steps)-1].turn(r) != turn {
		return activeTurnChanged()
	}
	if !p.owns(r.host, r.id) {
		return sourceAccessChanged()
	}
	return r.host.call(ctx, "CancelCascadeInvocation", map[string]string{"cascadeId": id}, &struct{}{})
}
func (p *gravityProvider) Send(ctx context.Context, id, text, client string) (protocol.SendReceipt, error) {
	r, err := p.lookup(ctx, id)
	if err != nil {
		return protocol.SendReceipt{}, err
	}
	change, _ := p.selection(r)
	return p.prompt(ctx, r, text, client, change)
}

func (r gravityRow) previousConfig(ctx context.Context) (map[string]json.RawMessage, error) {
	cfg := make(map[string]json.RawMessage)
	if r.StepCount > 0 {
		prev, err := r.steps(ctx, r.LastUserInputStepIndex, r.LastUserInputStepIndex+1)
		if err != nil {
			return nil, err
		}
		u := prev[0].UserInput
		if u == nil || json.Unmarshal(u.UserConfig, &cfg) != nil || cfg == nil {
			return nil, sourceUnsupported()
		}
	}
	return cfg, nil
}
func gravityPlanModel(cfg map[string]json.RawMessage) string {
	var planner struct{ PlanModel string }
	json.Unmarshal(cfg["plannerConfig"], &planner)
	return planner.PlanModel
}
func (r gravityRow) config(ctx context.Context, s protocol.SessionSettings) (map[string]json.RawMessage, error) {
	cfg, err := r.previousConfig(ctx)
	if err != nil {
		return nil, err
	}
	if s.Model.Known || s.Effort.Known || r.StepCount == 0 {
		models, err := r.host.models(ctx)
		if err != nil {
			return nil, err
		}
		choice, ok := models.choose(s, gravityPlanModel(cfg))
		if !ok {
			return nil, sourceUnsupported()
		}
		alias := choice.alias
		planner := map[string]json.RawMessage{}
		if raw, ok := cfg["plannerConfig"]; ok && (json.Unmarshal(raw, &planner) != nil || planner == nil) {
			return nil, sourceUnsupported()
		}
		planner["planModel"], _ = json.Marshal(alias)
		cfg["plannerConfig"], _ = json.Marshal(planner)
	}
	return cfg, nil
}
func (p *gravityProvider) prompt(ctx context.Context, r gravityRow, text, client string, change protocol.SettingsChange) (protocol.SendReceipt, error) {
	var receipt protocol.SendReceipt
	if !uuidPattern.MatchString(client) {
		return receipt, sourceUnsupported()
	}
	if r.active() {
		return receipt, activeTurnChanged()
	}
	cfg, err := r.config(ctx, change.Requested)
	if err != nil {
		return receipt, err
	}
	msg := map[string]any{"cascadeId": r.id, "items": []map[string]string{{"text": text}}, "clientMessageId": client, "cascadeConfig": cfg}
	if !p.owns(r.host, r.id) {
		return receipt, sourceAccessChanged()
	}
	if err = r.host.call(ctx, "SendUserCascadeMessage", msg, &struct{}{}); err != nil {
		return receipt, err
	}
	// Poll for the exact client ID. The native input must never be retransmitted
	// if the acknowledgement races the first step in the history stream.
	for i := 0; i < 12; i++ {
		next, err := p.lookup(ctx, r.id)
		if err != nil {
			return receipt, err
		}
		if next.key() != r.key() {
			return receipt, sourceAccessChanged()
		}
		steps, err := next.steps(ctx, r.StepCount, min(next.StepCount, r.StepCount+48))
		if err != nil {
			return receipt, err
		}
		for index, s := range steps {
			if s.UserInput == nil || s.UserInput.ClientMessageID != client {
				continue
			}
			p.mu.Lock()
			if change.ID != "" && p.selections[r.key()].ID == change.ID {
				delete(p.selections, r.key())
			}
			p.mu.Unlock()
			mid := "ag-" + providerIdentity(r.id, r.TrajectoryID, strconv.Itoa(r.StepCount+index))
			return protocol.SendReceipt{TurnID: s.turn(next), MessageID: mid, ClientID: client}, nil
		}
		select {
		case <-ctx.Done():
			return receipt, ctx.Err()
		case <-time.After(80 * time.Millisecond):
		}
	}
	return receipt, sourceAccessChanged()
}
func (p *gravityProvider) Create(ctx context.Context, text, client string, s protocol.SessionSettings) (protocol.Session, protocol.SendReceipt, error) {
	var empty protocol.Session
	var receipt protocol.SendReceipt
	if p.kind != "hub" || !uuidPattern.MatchString(client) || s.ServiceTier.Known || initialPermission(ctx) != "" {
		return empty, receipt, sourceUnsupported()
	}
	d, err := p.directory(ctx)
	if err != nil {
		return empty, receipt, err
	}
	if len(d.hosts) != 1 {
		return empty, receipt, sourceUnsupported()
	}
	h := d.hosts[0]
	r := gravityRow{host: h}
	if _, err = r.config(ctx, s); err != nil {
		return empty, receipt, err
	}
	var out struct{ CascadeID string }
	if err = h.call(ctx, "StartCascade", map[string]string{"source": "CORTEX_TRAJECTORY_SOURCE_CASCADE_CLIENT"}, &out); err != nil {
		return empty, receipt, err
	}
	if r, err = p.lookup(ctx, out.CascadeID); err != nil {
		return empty, receipt, err
	}
	if r.host.identity != h.identity || r.StepCount != 0 {
		return empty, receipt, sourceAccessChanged()
	}
	receipt, err = p.prompt(ctx, r, text, client, protocol.SettingsChange{Requested: s})
	return r.session(), receipt, err
}
