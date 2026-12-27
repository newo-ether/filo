package protocol

// ContextBreakdown belongs to the same native estimate as Runtime.ContextTokens.
type ContextBreakdown struct {
	SystemTokens            int  `json:"systemTokens"`
	ToolTokens              int  `json:"toolTokens"`
	MessageTokens           int  `json:"messageTokens"`
	CompactEnabled          bool `json:"compactEnabled"`
	CompactThresholdPercent int  `json:"compactThresholdPercent"`
}

// GenerationParameters is saved as one editor transaction. A null field inherits
// the native default. A missing parameters object leaves all overrides alone.
type GenerationParameters struct {
	ContextWindow    *int     `json:"contextWindow"`
	Temperature      *float64 `json:"temperature"`
	MaxTokens        *int     `json:"maxTokens"`
	TopP             *float64 `json:"topP"`
	FrequencyPenalty *float64 `json:"frequencyPenalty"`
	PresencePenalty  *float64 `json:"presencePenalty"`
}

// ComposerOptions carries native values. Absent switches are unavailable.
type ComposerOptions struct {
	// Nil means unsupported or unchanged. Empty string follows the global default.
	SystemPromptID *string               `json:"systemPromptId,omitempty"`
	BudgetEnabled  *bool                 `json:"budgetEnabled,omitempty"`
	BudgetTokens   *int                  `json:"budgetTokens,omitempty"`
	CodeExecution  *bool                 `json:"codeExecution,omitempty"`
	GoogleSearch   *bool                 `json:"googleSearch,omitempty"`
	NativeSearch   *bool                 `json:"nativeSearch,omitempty"`
	WebSearch      *bool                 `json:"webSearch,omitempty"`
	Shell          *bool                 `json:"shell,omitempty"`
	Parameters     *GenerationParameters `json:"parameters,omitempty"`
}

// ComposerState supplements existing model and runtime settings. Level and
// tier retain the remembered selection even while a switch is off.
type ComposerState struct {
	ComposerOptions
	ThinkingEnabled *bool                 `json:"thinkingEnabled,omitempty"`
	CanDisable      bool                  `json:"canDisable"`
	Efforts         []string              `json:"efforts"`
	Level           string                `json:"level"`
	RequiredBudget  bool                  `json:"requiredBudget"`
	Tier            string                `json:"tier,omitempty"`
	SearchProvider  string                `json:"searchProvider,omitempty"`
	DisabledGroups  []string              `json:"disabledGroups"`
	Defaults        *GenerationParameters `json:"defaults,omitempty"`
}

type ComposerPatch struct {
	ComposerOptions
	ExpectedModel string          `json:"expectedModel"`
	Groups        map[string]bool `json:"groups,omitempty"`
}

type ComposerTools struct {
	Model         string              `json:"model"`
	ToolSetTokens int                 `json:"toolSetTokens"`
	Groups        []ComposerToolGroup `json:"groups"`
}

type ComposerToolGroup struct {
	ID             string         `json:"id"`
	Unavailable    string         `json:"unavailable,omitempty"`
	CatalogEnabled bool           `json:"catalogEnabled"`
	Tools          []ComposerTool `json:"tools"`
}

type ComposerTool struct {
	Name        Text `json:"name"`
	Description Text `json:"description"`
	Tokens      int  `json:"tokens"`
}

// ComposerPreview contains picker metadata only. Prompt contents stay on the host.
type ComposerPreview struct {
	Model                string            `json:"model"`
	Prompts              []PromptChoice    `json:"prompts"`
	ActiveSystemPromptID string            `json:"activeSystemPromptId,omitempty"`
	ContextWindow        int               `json:"contextWindow,omitempty"`
	ContextTokens        int               `json:"contextTokens"`
	ContextBreakdown     *ContextBreakdown `json:"contextBreakdown,omitempty"`
}
type PromptChoice struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}
