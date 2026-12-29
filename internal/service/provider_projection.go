package service

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/newo-ether/filo/internal/protocol"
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

type textPart struct {
	Type string
	Text string
}

func textContent(parts []textPart) string {
	var text strings.Builder
	for _, part := range parts {
		if part.Type == "text" {
			text.WriteString(part.Text)
		}
	}
	return text.String()
}

// A queued item has its own ID. Only the provider can assign a message
// to a native turn, and only an echoed client UUID can reconcile the two.
type sourceInput struct {
	ID, ClientID, Text string
}

func (input sourceInput) appendMessage(page *protocol.ConversationPage, turn string, at protocol.Number) {
	page.Messages = append(page.Messages, protocol.Message{
		MessageIdentity: protocol.MessageIdentity{
			ID: input.ID, NativeID: input.ID, Role: "user", TurnID: turn,
			ClientID: nativeClientID(input.ClientID), Timestamp: at,
		},
		Text: protocol.Text(input.Text),
	})
}

func (input sourceInput) appendQueued(page *protocol.ConversationPage) {
	q := protocol.QueuedInput{ID: input.ID, Text: protocol.Text(input.Text)}
	if client := nativeClientID(input.ClientID); client != nil {
		q.ClientID = *client
	}
	page.Queued = append(page.Queued, q)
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
	answers, ok := question.Answers(input["answers"])
	if !ok {
		return nil, sourceUnsupported()
	}
	return answers, nil
}

func nativeApproval(id, turn, kind, summary string) *protocol.Question {
	return protocol.NewApproval(id, turn, kind, summary)
}

func supportsSelection(models []protocol.Model, key, effort string) bool {
	for _, model := range models {
		if model.ID == key && (effort == "" || slices.Contains(model.ReasoningEfforts, effort)) {
			return true
		}
	}
	return false
}
