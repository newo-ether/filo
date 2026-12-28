package protocol

import "encoding/json"

// ApprovalTool is an optional, display-only projection of the exact native
// action. The opaque pending request remains the only authority to reply.
// Never carry the raw permission envelope or unrelated message metadata.
type ApprovalTool struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// Question is an outstanding native request. Its opaque ID is meaningful only
// to the task executor that still holds the original JSON-RPC request.
type Question struct {
	// NoticeRef is a deduplication hint only. It can never identify a reply capability.
	NoticeRef    string         `json:"-"`
	ApprovalTool *ApprovalTool  `json:"approvalTool,omitempty"`
	Approval     string         `json:"approval,omitempty"`
	Async        bool           `json:"async,omitempty"`
	CancelTurn   bool           `json:"cancelTurn,omitempty"`
	ID           string         `json:"id"`
	TurnID       string         `json:"turnId"`
	Questions    []QuestionItem `json:"questions"`
}

type QuestionItem struct {
	ID            string           `json:"id"`
	Header        string           `json:"header,omitempty"`
	Question      string           `json:"question"`
	Options       []QuestionOption `json:"options,omitempty"`
	AllowMultiple bool             `json:"allowMultiple,omitempty"`
	Secret        bool             `json:"isSecret,omitempty"`
}

type QuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// NewApproval describes one native operation awaiting a one-time decision.
// The entire description must fit the card. Never authorize a truncated operation.
func NewApproval(id, turn, kind, summary string) *Question {
	if id == "" || turn == "" || summary == "" || len(summary) > 24000 {
		return nil
	}
	return &Question{ID: id, TurnID: turn, Approval: kind, Questions: []QuestionItem{{ID: "decision", Header: kind, Question: summary}}}
}

// Answers requires exactly the fields of this pending, non-secret question.
func (q *Question) Answers(input any) (map[string][]string, bool) {
	data, err := json.Marshal(input)
	var answers map[string][]string
	if q == nil || err != nil || json.Unmarshal(data, &answers) != nil || len(answers) != len(q.Questions) {
		return nil, false
	}
	for _, item := range q.Questions {
		if _, ok := answers[item.ID]; !ok || item.Secret {
			return nil, false
		}
	}
	return answers, true
}
