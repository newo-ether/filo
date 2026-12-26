package protocol

// Question is an outstanding native request. Its opaque ID is meaningful only
// to the task executor that still holds the original JSON-RPC request.
type Question struct {
	Approval   string         `json:"approval,omitempty"`
	Async      bool           `json:"async,omitempty"`
	CancelTurn bool           `json:"cancelTurn,omitempty"`
	ID         string         `json:"id"`
	TurnID     string         `json:"turnId"`
	Questions  []QuestionItem `json:"questions"`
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
