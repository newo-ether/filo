package service

import (
	"encoding/json"
	"github.com/newo-ether/filo/internal/protocol"
	"math"
	"slices"
	"strconv"
)

// Project a native assistant's ordered content into stable timeline items.
// Only published text and tool results are exposed. Provider-private metadata,
// hidden model inputs and native authentication fields never enter the page.
type sourcePart struct {
	Type, ID, Name, Text, Status string
	Input                        json.RawMessage
	Output                       string
	Duration                     int64
}

// Session catalogs and Android's Long decoder require whole Unix seconds.
// Message and activity time remain in milliseconds.
func nativeSeconds(ms int64) float64 {
	if ms <= 0 {
		return 0
	}
	return float64(ms / 1000)
}

func nativeTimestamp(v *int64) protocol.Number {
	if v == nil {
		return protocol.Number(math.NaN())
	}
	return protocol.Number(*v)
}
func nativeClientID(id string) *string {
	if !uuidPattern.MatchString(id) {
		return nil
	}
	return &id
}
func appendSourceParts(page *protocol.ConversationPage, nativeID, turn string, at protocol.Number, parts []sourcePart) {
	if turn == "" {
		turn = nativeID
	}
	for i, part := range parts {
		id := nativeID
		if i > 0 {
			id = "part-" + providerIdentity(nativeID, strconv.Itoa(i))
		}
		m := protocol.Message{MessageIdentity: protocol.MessageIdentity{ID: id, NativeID: nativeID, TurnID: turn, Timestamp: at, Role: "assistant"}}
		switch part.Type {
		case "text":
			if part.Text == "" {
				continue
			}
			m.Text = protocol.Text(part.Text)
		case "error":
			m.Text = protocol.Text(part.Text)
			m.Error = protocol.Known(true)
		case "reasoning", "tool":
			a := &protocol.Activity{State: part.Status}
			if part.Duration > 0 {
				a.DurationMs = protocol.Known(float64(part.Duration))
			}
			if part.Type == "reasoning" {
				a.Type = "thought"
			} else {
				a.Type, a.ToolName = "tool", part.Name
				if len(part.Input) > 0 {
					a.Arguments = protocol.Known(protocol.Text(part.Input))
				}
				if part.Output != "" {
					a.Result = protocol.Known(protocol.Text(part.Output))
				}
			}
			m.Activity = a
		default:
			continue
		}
		page.Messages = append(page.Messages, m)
	}
}
func parseNativeAnswers(input map[string]any, question *protocol.Question) (map[string][]string, error) {
	if question == nil || input["requestId"] != question.ID || input["turnId"] != question.TurnID || question.ID == "" {
		return nil, activeTurnChanged()
	}
	data, err := json.Marshal(input["answers"])
	var answers map[string][]string
	if err != nil || json.Unmarshal(data, &answers) != nil || len(answers) != len(question.Questions) {
		return nil, sourceUnsupported()
	}
	for _, q := range question.Questions {
		if _, ok := answers[q.ID]; !ok || q.Secret {
			return nil, sourceUnsupported()
		}
	}
	return answers, nil
}
func nativeApproval(id, turn, kind, summary string) *protocol.Question {
	if id == "" || turn == "" || summary == "" || len(summary) > 24000 {
		return nil
	}
	return &protocol.Question{ID: id, TurnID: turn, Approval: kind, Questions: []protocol.QuestionItem{{ID: "decision", Header: kind, Question: summary}}}
}

func supportsSelection(models []protocol.Model, key, effort string) bool {
	for _, model := range models {
		if model.ID == key && (effort == "" || slices.Contains(model.ReasoningEfforts, effort)) {
			return true
		}
	}
	return false
}
