package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

const gravityPageSize = 48

type gravityStep struct {
	Type, Status string
	Metadata     struct {
		CreatedAt, StartedAt, CompletedAt, FinishedGeneratingAt time.Time
		ExecutionID, GeneratorModel                             string
		ToolCall                                                struct{ ID, Name, ArgumentsJSON string }
		ModelUsage                                              gravityModelUsage
		SourceTrajectoryStepInfo                                struct {
			CascadeID, TrajectoryID string
			StepIndex               int
		}
	}
	UserInput *struct {
		UserResponse, ClientMessageID string
		Items                         []struct{ Text string }
		// Except for model selection and the checkpoint limit the configuration is opaque. It
		// remains on the private worker and is never sent to the phone.
		UserConfig json.RawMessage
	}
	PlannerResponse *struct{ Response, ModifiedResponse string }
	RunCommand      *struct {
		CommandLine    string
		ExitCode       *int
		CombinedOutput struct{ Full string }
	}
	ErrorMessage *struct {
		Error struct {
			UserErrorMessage, ShortError string
			ErrorCode                    int
		}
	}
	Error                *struct{ ShortError string }
	RequestedInteraction *gravityInteraction
}

type gravitySteps struct {
	limit int
	items []gravityStep
}

// The native API accepts an offset but can stream all remaining steps. Stop
// decoding at the page boundary and never request the full agent trace.
func (s *gravitySteps) decode(response *http.Response) error {
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return errors.New("Antigravity history unavailable")
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, 16<<20))
	if first, err := decoder.Token(); err != nil || first != json.Delim('{') {
		return sourceUnsupported()
	}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return sourceUnsupported()
		}
		if key != "steps" {
			var skip json.RawMessage
			if decoder.Decode(&skip) != nil {
				return sourceUnsupported()
			}
			continue
		}
		if begin, err := decoder.Token(); err != nil || begin != json.Delim('[') {
			return sourceUnsupported()
		}
		for len(s.items) < s.limit && decoder.More() {
			var step gravityStep
			if decoder.Decode(&step) != nil {
				return sourceUnsupported()
			}
			s.items = append(s.items, step)
		}
		if len(s.items) != s.limit {
			return sourceAccessChanged()
		}
		return nil
	}
	return sourceAccessChanged()
}

func gravityPath(raw string) string {
	uri, err := url.Parse(raw)
	if err != nil || uri.Scheme != "file" || uri.Host != "" {
		return ""
	}
	path := uri.Path
	if len(path) >= 3 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	return filepath.FromSlash(path)
}

func (r gravityRow) steps(ctx context.Context, start, end int) ([]gravityStep, error) {
	if start < 0 || end < start || end > r.StepCount || end-start > 64 {
		return nil, sourceUnsupported()
	}
	if start == end {
		return nil, nil
	}
	batch := gravitySteps{limit: end - start}
	if err := r.host.call(ctx, "GetCascadeTrajectorySteps", map[string]any{"cascadeId": r.id, "stepOffset": start}, &batch); err != nil {
		return nil, err
	}
	for i, s := range batch.items {
		ref := s.Metadata.SourceTrajectoryStepInfo
		if ref.CascadeID != "" && (ref.CascadeID != r.id || ref.TrajectoryID != r.TrajectoryID || ref.StepIndex != start+i) {
			return nil, sourceAccessChanged()
		}
	}
	return batch.items, nil
}

func (s gravityStep) turn(r gravityRow) string {
	if id := s.Metadata.ExecutionID; validSessionRef(id) {
		return id
	}
	return providerIdentity(r.id, r.TrajectoryID, strconv.Itoa(r.LastUserInputStepIndex))
}
func (s gravityStep) tool() sourcePart {
	tool := s.Metadata.ToolCall
	p := sourcePart{Type: "tool", ID: tool.ID, Name: tool.Name, Status: "running"}
	if json.Valid([]byte(tool.ArgumentsJSON)) {
		p.Input = json.RawMessage(tool.ArgumentsJSON)
	}
	switch s.Status {
	case "CORTEX_STEP_STATUS_DONE":
		p.Status = "succeeded"
	case "CORTEX_STEP_STATUS_ERROR", "CORTEX_STEP_STATUS_CANCELED", "CORTEX_STEP_STATUS_CANCELLED":
		p.Status = "failed"
	}
	if s.Error != nil {
		p.Output = s.Error.ShortError
		p.Status = "failed"
	}
	if cmd := s.RunCommand; cmd != nil {
		if cmd.ExitCode != nil {
			p.Output = "Command returned " + strconv.Itoa(*cmd.ExitCode)
			if cmd.CombinedOutput.Full != "" {
				p.Output += "\n" + cmd.CombinedOutput.Full
			}
			if *cmd.ExitCode != 0 {
				p.Status = "failed"
			}
		}
	}
	if !s.Metadata.StartedAt.IsZero() && s.Metadata.CompletedAt.After(s.Metadata.StartedAt) {
		p.Duration = s.Metadata.CompletedAt.Sub(s.Metadata.StartedAt).Milliseconds()
	}
	return p
}

func projectGravity(page *protocol.ConversationPage, r gravityRow, start int, steps []gravityStep, models gravityModelData) {
	for i, s := range steps {
		id := "ag-" + providerIdentity(r.id, r.TrajectoryID, strconv.Itoa(start+i))
		turn := s.turn(r)
		at := nativeTimestamp(nil)
		if !s.Metadata.CreatedAt.IsZero() {
			at = protocol.Number(s.Metadata.CreatedAt.UnixMilli())
		}
		var part sourcePart
		switch {
		case s.UserInput != nil:
			u := s.UserInput
			text := u.UserResponse
			if text == "" {
				for _, item := range u.Items {
					text += item.Text
				}
			}
			if text == "" {
				continue
			}
			m := protocol.Message{MessageIdentity: protocol.MessageIdentity{ID: id, NativeID: id, TurnID: turn, Timestamp: at, Role: "user", ClientID: nativeClientID(u.ClientMessageID)}, Text: protocol.Text(text)}
			page.Messages = append(page.Messages, m)
			continue
		case s.PlannerResponse != nil:
			text := s.PlannerResponse.ModifiedResponse
			if text == "" {
				text = s.PlannerResponse.Response
			}
			part = sourcePart{Type: "text", Text: text}
		case s.ErrorMessage != nil:
			e := s.ErrorMessage.Error
			msg := e.UserErrorMessage
			if msg == "" {
				msg = e.ShortError
			}
			if msg == "" {
				msg = "Antigravity could not complete this request"
			}
			if e.ErrorCode == 403 {
				msg = "Antigravity denied model access (403). Check account verification and plan access in Antigravity."
			}
			part = sourcePart{Type: "error", Text: msg}
		case s.Metadata.ToolCall.Name != "":
			part = s.tool()
		default:
			continue
		}
		before := len(page.Messages)
		appendSourceParts(page, id, turn, at, []sourcePart{part})
		if before < len(page.Messages) && s.PlannerResponse != nil {
			s.messageInfo(&page.Messages[before], models)
		}
	}
}

func (p *gravityProvider) Page(ctx context.Context, id, cursor string) (protocol.ConversationPage, error) {
	var page protocol.ConversationPage
	d, err := p.directory(ctx)
	if err != nil {
		return page, err
	}
	row, ok := d.rows[id]
	if !ok {
		return page, protocol.ErrSessionGone
	}
	if row.observer != nil {
		projected, err := row.observer.page(ctx, row, cursor)
		if err != nil {
			return page, err
		}
		projected.Access = row.observationGrant(d.scope)
		return projected, nil
	}
	page.Access = row.sessionGrant(d.scope, p.kind)
	end := row.StepCount
	if cursor != "" {
		bound, cut, ok := strings.Cut(cursor, "/")
		n, e := strconv.Atoi(cut)
		if !ok || e != nil || n <= 0 || n > end || bound != row.TrajectoryID {
			return page, sourceAccessChanged()
		}
		end = n
	}
	start := max(0, end-gravityPageSize)
	steps, err := row.steps(ctx, start, end)
	if err != nil {
		return page, err
	}
	if start > 0 {
		v := row.TrajectoryID + "/" + strconv.Itoa(start)
		page.NextCursor = &v
	}
	models, modelErr := row.host.models(ctx)
	if modelErr != nil {
		models = gravityModelData{}
	}
	projectGravity(&page, row, start, steps, models)
	// With multiple roots, relative links are ambiguous.
	if len(row.Workspaces) == 1 {
		page.ImageRoot = row.session().Cwd
	}
	if cursor == "" {
		page.Runtime = p.runtime(ctx, row, steps, models)
	}
	return page, nil
}

// Proto JSON may represent an int64 checkpoint limit as a decimal string.
func gravityContextWindow(cfg map[string]json.RawMessage) *float64 {
	var checkpoint struct{ MaxTokenLimit json.Number }
	if json.Unmarshal(cfg["checkpointConfig"], &checkpoint) != nil {
		return nil
	}
	n, err := checkpoint.MaxTokenLimit.Float64()
	if err != nil || n <= 0 || !meterNumber(n) {
		return nil
	}
	return &n
}

func (p *gravityProvider) runtime(ctx context.Context, r gravityRow, steps []gravityStep, data gravityModelData) *protocol.Runtime {
	title := r.session().Title
	rt := &protocol.Runtime{Title: &title, Status: "idle"}
	var model, plan string
	for _, s := range steps {
		if m := s.Metadata.GeneratorModel; m != "" {
			model = m
		}
		if u := s.UserInput; u != nil {
			var cfg map[string]json.RawMessage
			if json.Unmarshal(u.UserConfig, &cfg) == nil {
				plan = gravityPlanModel(cfg)
				rt.ContextWindow = gravityContextWindow(cfg)
			}
		}
	}
	rt.ContextTokens = gravityOccupancy(steps)
	if len(steps) < r.StepCount && r.LastUserInputStepIndex < r.StepCount-len(steps) {
		if cfg, err := r.previousConfig(ctx); err == nil {
			plan = gravityPlanModel(cfg)
			rt.ContextWindow = gravityContextWindow(cfg)
		}
	}
	if len(data.ClientModelConfigs) > 0 {
		if plan == "" && model == "" {
			model = data.DefaultOverrideModelConfig.ModelOrAlias.Model
		}
		for _, alias := range []string{plan, model} {
			if choice, ok := data.current(alias); ok {
				rt.Model = &choice.id
				if choice.effort != "" {
					rt.Effort = protocol.Known(&choice.effort)
				}
				break
			}
		}
	}
	if pending, ok := p.selection(r); ok {
		rt.SettingsChange = &pending
	}
	if r.active() {
		rt.Status = "active"
		rt.ActiveTurnID, rt.Question = r.activeRequest(steps)
		rt.ActiveTurnHasUserMessage = protocol.Known(len(steps) > 0)
	}
	return rt
}
