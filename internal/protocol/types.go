// Package protocol defines the bounded public Filo wire format. Native ownership
// and transport authentication belong to their respective adapters.
package protocol

import "encoding/json"

// Optional retains the wire distinction between an absent value and an explicit
// native default (JSON null). In particular, unknown service tier is not default.
type Optional[T any] struct {
	Value T
	Known bool
}

func Known[T any](value T) Optional[T]             { return Optional[T]{Value: value, Known: true} }
func (o Optional[T]) IsZero() bool                 { return !o.Known }
func (o Optional[T]) MarshalJSON() ([]byte, error) { return json.Marshal(o.Value) }
func (o *Optional[T]) UnmarshalJSON(data []byte) error {
	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	o.Value, o.Known = value, true
	return nil
}

type Session struct {
	// Draft is private catalog evidence, never a change to ownership or lookup.
	Draft     bool              `json:"-"`
	ParentID  string            `json:"parentId,omitempty"`
	AgentName string            `json:"agentName,omitempty"`
	Access    *SessionAccess    `json:"access,omitempty"`
	ID        string            `json:"id"`
	Title     Text              `json:"title"`
	Cwd       string            `json:"cwd"`
	UpdatedAt float64           `json:"updatedAt"`
	Status    Optional[*string] `json:"status,omitzero"`
}

// MessageActions are native authorizations on one visible branch anchor.
// Revision is opaque and separate from the payload cache digest.
type MessageActions struct {
	MessageID        string `json:"messageId"`
	Revision         string `json:"revision"`
	Regenerate       bool   `json:"regenerate,omitempty"`
	Fork             bool   `json:"fork,omitempty"`
	ForkConversation bool   `json:"forkConversation,omitempty"`
	Edit             bool   `json:"edit,omitempty"`
	Delete           bool   `json:"delete,omitempty"`
	BranchIndex      int    `json:"branchIndex"`
	BranchCount      int    `json:"branchCount"`
}

// MessageTokenUsage is reported by the owner of one visible assistant message.
// Optional counters preserve the distinction between unavailable and zero.
// No raw provider data or credentials are forwarded.
type MessageTokenUsage struct {
	TotalTokenCount           int64  `json:"totalTokenCount"`
	InputTokenCount           *int64 `json:"inputTokenCount,omitempty"`
	CachedInputTokenCount     *int64 `json:"cachedInputTokenCount,omitempty"`
	CacheWriteInputTokenCount *int64 `json:"cacheWriteInputTokenCount,omitempty"`
	UncachedInputTokenCount   *int64 `json:"uncachedInputTokenCount,omitempty"`
	OutputTokenCount          *int64 `json:"outputTokenCount,omitempty"`
	ReasoningTokenCount       *int64 `json:"reasoningTokenCount,omitempty"`
	GenerationDurationMs      *int64 `json:"generationDurationMs,omitempty"`
}

// RetryProgress describes a live model retry. The client supplies localized text.
type RetryProgress struct {
	Attempt int `json:"attempt"`
	Maximum int `json:"maximum"`
}

type MessageIdentity struct {
	AskUserReply     bool               `json:"askUserReply,omitempty"`
	GenerationStatus string             `json:"generationStatus,omitempty"`
	ErrorCode        string             `json:"errorCode,omitempty"`
	Retry            *RetryProgress     `json:"retry,omitempty"`
	TokenUsage       *MessageTokenUsage `json:"tokenUsage,omitempty"`
	Actions          *MessageActions    `json:"actions,omitempty"`
	ModelName        string             `json:"modelName,omitempty"`
	Compaction       string             `json:"compaction,omitempty"`
	Phase            string             `json:"phase,omitempty"`
	ID               string             `json:"id"`
	TurnID           string             `json:"turnId"`
	GroupID          string             `json:"groupId,omitempty"`
	NativeID         string             `json:"nativeId,omitempty"`
	TextOffset       Optional[int]      `json:"textOffset,omitzero"`
	TextContinues    Optional[bool]     `json:"textContinues,omitzero"`
	ClientID         *string            `json:"clientId"`
	Role             string             `json:"role"`
	Timestamp        Number             `json:"timestamp"`
	Error            Optional[bool]     `json:"error,omitzero"`
}

type Activity struct {
	DisplayName      string            `json:"displayName,omitempty"`
	Target           string            `json:"target,omitempty"`
	DisplayState     string            `json:"displayState,omitempty"`
	ProgressFraction *float64          `json:"progressFraction,omitempty"`
	ResultText       *Text             `json:"resultText,omitempty"`
	StructuredResult *Text             `json:"structuredResult,omitempty"`
	Deferred         bool              `json:"deferred,omitempty"`
	Type             string            `json:"type"`
	ToolName         string            `json:"toolName,omitempty"`
	Arguments        Optional[Text]    `json:"arguments,omitzero"`
	Result           Optional[Text]    `json:"result,omitzero"`
	State            string            `json:"state,omitempty"`
	DurationMs       Optional[float64] `json:"durationMs,omitzero"`
	ImagePath        Optional[string]  `json:"imagePath,omitzero"`
}

type Artifact struct {
	Reference  string `json:"reference,omitempty"`
	CacheVideo bool   `json:"-"`
	InlineLink string `json:"inlineLink,omitempty"`
	Name       string `json:"name"`
	MIME       string `json:"mime"`
	Relative   string `json:"-"`
}

type Message struct {
	BodyCreatedAt int64      `json:"bodyCreatedAt,omitempty"`
	Artifacts     []Artifact `json:"artifacts,omitempty"`
	ImageRoot     string     `json:"-"`
	MessageIdentity
	Text Text `json:"text"`
	// Agora Desktop carries visible compaction details outside ordinary text.
	CompactDetail *Text `json:"compactDetail,omitempty"`
	// Native paths remain in the ordinary-user process. The gateway receives
	// opaque image slots and reuses the worker's authenticated image route.
	UserImagePaths  []string  `json:"-"`
	AttachmentNames []string  `json:"attachmentNames,omitempty"`
	ImageLinks      []string  `json:"imageLinks,omitempty"`
	Activity        *Activity `json:"activity,omitempty"`
}

type ActivityNode struct {
	Type       string            `json:"type"`
	State      string            `json:"state,omitempty"`
	DurationMs Optional[float64] `json:"durationMs,omitzero"`
	HasImage   Optional[bool]    `json:"hasImage,omitzero"`
}

type MessageNode struct {
	MessageIdentity
	HasCompactDetail bool          `json:"hasCompactDetail,omitempty"`
	ImageCount       Optional[int] `json:"imageCount,omitzero"`
	Revision         string        `json:"revision"`
	TextLength       int           `json:"textLength"`
	HasContent       bool          `json:"hasContent"`
	Activity         *ActivityNode `json:"activity,omitempty"`
}

type SessionStatus struct {
	NoticeRef       string  `json:"-"`
	RequestID       string  `json:"requestId,omitempty"`
	Approval        bool    `json:"approval,omitempty"`
	ID              string  `json:"id"`
	Status          *string `json:"status"`
	ActiveTurnID    *string `json:"activeTurnId"`
	CompletedTurnID *string `json:"completedTurnId"`
	HasUnreadTurn   bool    `json:"hasUnreadTurn"`
	// Applies to CompletedTurnID only. A new turn may already be active.
	SilentCompletion bool `json:"silentCompletion,omitempty"`
}

type SessionPage struct {
	Sessions   []Session       `json:"sessions"`
	NextCursor *string         `json:"nextCursor"`
	Statuses   []SessionStatus `json:"statuses,omitzero"`
}

type QueuedInput struct {
	Removable       bool   `json:"removable,omitempty"`
	AttachmentCount int    `json:"attachmentCount,omitempty"`
	ID              string `json:"id"`
	ClientID        string `json:"clientId"`
	Text            Text   `json:"text"`
}

type PlanStep struct {
	Content string `json:"content"`
	Status  string `json:"status"`
}

type ThreadGoal struct {
	Objective string `json:"objective"`
	Status    string `json:"status"`
}

type Runtime struct {
	ContextBreakdown         *ContextBreakdown `json:"contextBreakdown,omitempty"`
	Composer                 *ComposerState    `json:"composer,omitempty"`
	PendingPermission        string            `json:"pendingPermission,omitempty"`
	Compacting               bool              `json:"compacting,omitempty"`
	Permission               string            `json:"permission,omitempty"`
	Plan                     []PlanStep        `json:"plan,omitempty"`
	Goal                     *ThreadGoal       `json:"goal,omitempty"`
	Question                 *Question         `json:"question,omitempty"`
	Title                    *Text             `json:"title,omitempty"`
	SettingsChange           *SettingsChange   `json:"settingsChange,omitempty"`
	Status                   string            `json:"status"`
	ActiveTurnID             *string           `json:"activeTurnId"`
	Model                    *string           `json:"model"`
	ContextTokens            *float64          `json:"contextTokens"`
	ContextWindow            *float64          `json:"contextWindow"`
	CompletedTurnID          Optional[*string] `json:"completedTurnId,omitzero"`
	ActiveTurnHasUserMessage Optional[bool]    `json:"activeTurnHasUserMessage,omitzero"`
	ServiceTierKnown         Optional[bool]    `json:"serviceTierKnown,omitzero"`
	Effort                   Optional[*string] `json:"effort,omitzero"`
	ServiceTier              Optional[*string] `json:"serviceTier,omitzero"`
}

// InputReceipt proves a native user item independently of the visible page.
// Producers retain at most 128 receipts, unique by nonblank client identity.
type InputReceipt struct {
	Kind      string `json:"kind,omitempty"`
	State     string `json:"state,omitempty"`
	ClientID  string `json:"clientId"`
	TurnID    string `json:"turnId"`
	MessageID string `json:"messageId"`
}

type ChildAgent struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ConversationPage struct {
	Agents        *[]ChildAgent    `json:"agents,omitempty"`
	ImageRoot     string           `json:"-"`
	Access        *SessionAccess   `json:"access,omitempty"`
	PageCursor    Optional[string] `json:"pageCursor,omitzero"`
	Nodes         []MessageNode    `json:"nodes,omitempty"`
	Messages      []Message        `json:"messages"`
	NextCursor    *string          `json:"nextCursor"`
	Queued        []QueuedInput    `json:"queued"`
	Runtime       *Runtime         `json:"runtime,omitempty"`
	InputReceipts []InputReceipt   `json:"inputReceipts,omitempty"`
}

// TopologyPage omits message bodies and the page cursor, and requires the node
// list. Message bodies remain in the recoverable payload cache.
type TopologyPage struct {
	Access        *SessionAccess `json:"access,omitempty"`
	Nodes         []MessageNode  `json:"nodes"`
	NextCursor    *string        `json:"nextCursor"`
	Queued        []QueuedInput  `json:"queued"`
	Runtime       *Runtime       `json:"runtime,omitempty"`
	InputReceipts []InputReceipt `json:"inputReceipts,omitempty"`
}

type ServiceTier struct {
	ID          string `json:"id"`
	Name        Text   `json:"name"`
	Description Text   `json:"description"`
}

type Model struct {
	Composer               *ComposerState    `json:"composer,omitempty"`
	ID                     string            `json:"id"`
	Name                   Text              `json:"name"`
	IsDefault              bool              `json:"isDefault"`
	ReasoningEfforts       []string          `json:"reasoningEfforts,omitzero"`
	DefaultReasoningEffort Optional[*string] `json:"defaultReasoningEffort,omitzero"`
	ServiceTiers           []ServiceTier     `json:"serviceTiers,omitzero"`
	DefaultServiceTier     Optional[*string] `json:"defaultServiceTier,omitzero"`
}

type SessionSettings struct {
	Composer    *ComposerPatch    `json:"composer,omitempty"`
	Model       Optional[string]  `json:"model,omitzero"`
	Effort      Optional[string]  `json:"effort,omitzero"`
	ServiceTier Optional[*string] `json:"serviceTier,omitzero"`
}

type SettingsChange struct {
	ID           string          `json:"id"`
	State        string          `json:"state"`
	Requested    SessionSettings `json:"requested"`
	ActualModel  string          `json:"actualModel,omitempty"`
	ActualEffort string          `json:"actualEffort,omitempty"`
	TurnID       string          `json:"turnId,omitempty"`
}

type SendReceipt struct {
	Kind      string `json:"kind,omitempty"`
	State     string `json:"state,omitempty"`
	MessageID string `json:"messageId,omitempty"`
	TurnID    string `json:"turnId"`
	ClientID  string `json:"clientId"`
}

// ServiceInfo is the immutable capability advertisement included in /v1/info.
// Field order preserves the serialized key order observed by clients.
type ServiceInfo struct {
	ProtocolVersion      int    `json:"protocolVersion"`
	Agent                string `json:"agent"`
	SessionMode          string `json:"sessionMode"`
	MessageDelivery      string `json:"messageDelivery"`
	OutputMode           string `json:"outputMode"`
	SupportsStop         bool   `json:"supportsStop"`
	SupportsApprovals    bool   `json:"supportsApprovals"`
	SupportsActivity     bool   `json:"supportsActivity"`
	SupportsSettings     bool   `json:"supportsSettings"`
	SupportsLazyMessages bool   `json:"supportsLazyMessages"`
}

// CodexServiceInfo advertises the supported Codex adapter capabilities.
var CodexServiceInfo = ServiceInfo{
	ProtocolVersion:      2,
	Agent:                "codex",
	SessionMode:          "existing",
	MessageDelivery:      "native-steer",
	OutputMode:           "live-messages",
	SupportsStop:         true,
	SupportsApprovals:    false,
	SupportsActivity:     true,
	SupportsSettings:     true,
	SupportsLazyMessages: true,
}
