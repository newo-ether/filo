package service

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	"github.com/newo-ether/filo/internal/protocol"
)

type codePermission struct {
	ID, SessionID, Action, Message string
	Resources                      []string
	Source                         struct{ Type, ID, MessageID string }
}
type codeForm struct {
	ID, SessionID, Title string
	Fields               []struct {
		Key, Title, Description, Type, Format string
		Hidden, Custom, Required              bool
		When                                  []json.RawMessage
		Options                               []struct{ Value, Label, Description string }
	}
}
type codePending struct {
	question *protocol.Question
	reply    string
	form     *codeForm
}

func (p *openCodeProvider) pending(ctx context.Context, row openCodeSession, turn string, messages []openCodeMessage) (*codePending, error) {
	id := row.ID
	prefix := "session/" + url.PathEscape(id)
	var perms struct{ Data []codePermission }
	if err := p.request(ctx, prefix+"/permission", nil, &perms); err != nil {
		return nil, err
	}
	for _, perm := range perms.Data {
		if perm.SessionID != id || !validSessionRef(perm.ID) || perm.Action == "" {
			continue
		}
		detail := strings.TrimSpace(perm.Action + "\n" + strings.Join(perm.Resources, "\n") + "\n" + perm.Message)
		// Read and answer bind the same operation. On reply, fetch the current
		// tool again, never a similarly named call from an earlier message.
		if messages == nil && perm.Source.Type == "tool" {
			var current openCodePage[openCodeMessage]
			if err := p.request(ctx, prefix+"/message"+openCodeQuery(""), nil, &current); err != nil {
				return nil, err
			}
			messages = current.Data
		}
		tool := perm.preview(row.directory(), messages)
		preview, _ := json.Marshal(tool)
		key := "permission-" + providerIdentity(id, turn, perm.ID, detail, perm.Source.ID, perm.Source.MessageID, string(preview))
		kind := "commandExecution"
		if perm.Action == "edit" || perm.Action == "write" {
			kind = "fileChange"
		}
		q := nativeApproval(key, turn, kind, detail)
		if q != nil {
			q.ApprovalTool = tool
			return &codePending{question: q, reply: prefix + "/permission/" + url.PathEscape(perm.ID) + "/reply"}, nil
		}
	}
	var forms struct{ Data []codeForm }
	if err := p.request(ctx, prefix+"/form", nil, &forms); err != nil {
		return nil, err
	}
	for _, form := range forms.Data {
		if form.SessionID != id || !validSessionRef(form.ID) {
			continue
		}
		if q := form.project(turn); q != nil {
			return &codePending{q, prefix + "/form/" + url.PathEscape(form.ID) + "/reply", &form}, nil
		}
	}
	return nil, nil
}

func (f codeForm) project(turn string) *protocol.Question {
	if len(f.Fields) == 0 || len(f.Fields) > 32 {
		return nil
	}
	b, _ := json.Marshal(f)
	q := &protocol.Question{TurnID: turn, ID: "form-" + providerIdentity(turn, string(b))}
	seen := map[string]bool{}
	for _, field := range f.Fields {
		if field.Key == "" || seen[field.Key] || field.Hidden || field.Type != "string" || len(field.When) != 0 || field.Format == "password" {
			return nil
		}
		seen[field.Key] = true
		prompt := strings.TrimSpace(field.Title + "\n" + field.Description)
		if prompt == "" {
			prompt = field.Key
		}
		item := protocol.QuestionItem{ID: field.Key, Header: f.Title, Question: prompt}
		labels := map[string]bool{}
		for _, o := range field.Options {
			if o.Label == "" || labels[o.Label] {
				return nil
			}
			labels[o.Label] = true
			item.Options = append(item.Options, protocol.QuestionOption{Label: o.Label, Description: o.Description})
		}
		q.Questions = append(q.Questions, item)
	}
	return q
}

func (p *openCodeProvider) Answer(ctx context.Context, id string, input map[string]any) error {
	row, err := p.session(ctx, id)
	if err != nil {
		return err
	}
	turn := row.activeTurn()
	if turn == "" || input["turnId"] != turn {
		return activeTurnChanged()
	}
	current, err := p.pending(ctx, row, turn, nil)
	if err != nil {
		return err
	}
	if current == nil {
		return activeTurnChanged()
	}
	values, err := parseNativeAnswers(input, current.question)
	if err != nil {
		return err
	}
	if current.form == nil {
		v := values["decision"]
		if len(v) != 1 {
			return sourceUnsupported()
		}
		decision := map[string]string{"allow-once": "once", "deny": "reject"}[v[0]]
		if decision == "" {
			return sourceUnsupported()
		}
		return p.request(ctx, current.reply, map[string]any{"decision": decision}, nil)
	}
	answer := map[string]string{}
	for _, field := range current.form.Fields {
		v := values[field.Key]
		if len(v) == 0 && !field.Required {
			continue
		}
		if len(v) != 1 || field.Required && v[0] == "" {
			return sourceUnsupported()
		}
		if len(field.Options) == 0 || field.Custom {
			answer[field.Key] = v[0]
		}
		for _, o := range field.Options {
			if o.Label == v[0] {
				answer[field.Key] = o.Value
				break
			}
		}
		if _, ok := answer[field.Key]; !ok {
			return sourceUnsupported()
		}
	}
	return p.request(ctx, current.reply, map[string]any{"answer": answer}, nil)
}
