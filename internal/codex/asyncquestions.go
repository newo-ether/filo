package codex

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/newo-ether/filo/internal/nativejson"
	"github.com/newo-ether/filo/internal/protocol"
)

// Async agent questions have no unresolved JSON-RPC request. Only the structured
// item can create a card. Never infer a question from Markdown or tool output.
func (inbox *questionInbox) observeAsync(fields map[string]any, current string) bool {
	turn := nativejson.Text(fields["turnId"])
	if turn == "" || current != "" && current != turn {
		return false
	}
	item, _ := nativejson.Fields(fields["item"])
	if nativejson.Text(item["type"]) == "userMessage" {
		return inbox.settleAsyncAnswer(turn, item)
	}
	id := nativejson.Text(item["id"])
	if nativejson.Text(item["type"]) != "agentMessage" || nativejson.Text(item["delivery"]) != "async" ||
		!strings.HasPrefix(id, "call_") || len(id) > 256 {
		return false
	}
	for _, q := range *inbox {
		if q.asyncID == id {
			return false
		}
	}
	var questions []struct {
		Title    string
		Options  []string
		IsSecret bool
	}
	data := executorEncode(item["questions"])
	if len(data) > 65536 || json.Unmarshal(data, &questions) != nil {
		return false
	}
	prompt := protocol.Question{TurnID: turn}
	for i, question := range questions {
		entry := protocol.QuestionItem{ID: strconv.Itoa(i), Question: question.Title, Secret: question.IsSecret}
		for _, label := range question.Options {
			entry.Options = append(entry.Options, protocol.QuestionOption{Label: label})
		}
		prompt.Questions = append(prompt.Questions, entry)
	}
	if !validQuestion(prompt) || len(executorEncode(prompt)) > 65000 || !inbox.add(id, &prompt) {
		return false
	}
	entry := &(*inbox)[len(*inbox)-1]
	entry.asyncID = id
	entry.requestID = nil
	return true
}

const replyStart = "<send_user_message_question_reply>"
const replyEnd = "</send_user_message_question_reply>"

type asyncAnswer struct {
	ID       string `json:"questionItemId"`
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

func questionItemID(call string, index int) string {
	return string(executorEncode([]any{"request_user_input_async", call, index}))
}

// A reply from Desktop also resolves the corresponding mobile card.
func (inbox *questionInbox) settleAsyncAnswer(turn string, item map[string]any) bool {
	content, _ := item["content"].([]any)
	for _, raw := range content {
		part, _ := nativejson.Fields(raw)
		text := strings.TrimSpace(nativejson.Text(part["text"]))
		if !strings.HasPrefix(text, replyStart) || !strings.HasSuffix(text, replyEnd) || len(text) > 256*1024 {
			continue
		}
		var replies []asyncAnswer
		if json.Unmarshal([]byte(text[len(replyStart):len(text)-len(replyEnd)]), &replies) != nil {
			continue
		}
		for i, q := range *inbox {
			if q.asyncID == "" || q.prompt.TurnID != turn {
				continue
			}
			for _, answer := range replies {
				for index := range q.prompt.Questions {
					if answer.ID == questionItemID(q.asyncID, index) {
						*inbox = append((*inbox)[:i], (*inbox)[i+1:]...)
						return true
					}
				}
			}
		}
	}
	return false
}

// Steer the original active turn with the Desktop reply envelope. Consume the
// nonce before dispatch. A lost response must not retry a possibly accepted input.
func asyncReply(thread string, q pendingQuestion, answers map[string][]string) (func(*Rpc) error, error) {
	var replies []asyncAnswer
	for i, item := range q.prompt.Questions {
		answer := strings.TrimSpace(strings.Join(answers[item.ID], "\n"))
		if answer != "" {
			replies = append(replies, asyncAnswer{questionItemID(q.asyncID, i), item.Question, answer})
		}
	}
	if len(replies) == 0 {
		return func(*Rpc) error { return nil }, nil
	}
	body, err := json.Marshal(replies)
	if err != nil || len(body) > 256*1024 {
		return nil, rejectExecutor("Invalid async reply")
	}
	text := replyStart + "\n" + string(body) + "\n" + replyEnd
	return func(rpc *Rpc) error {
		value, err := rpc.Request("turn/steer", map[string]any{
			"threadId": thread, "expectedTurnId": q.prompt.TurnID,
			"input": []any{map[string]any{"type": "text", "text": text, "text_elements": []any{}}},
		})
		if err != nil {
			return err
		}
		fields, _ := nativejson.Fields(value)
		if nativejson.Text(fields["turnId"]) != q.prompt.TurnID {
			return rejectExecutor("Async reply was not confirmed")
		}
		return nil
	}, nil
}
