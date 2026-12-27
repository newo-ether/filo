package service

import (
	"encoding/json"
	"math"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

// Protobuf uses decimal strings for int64. The transcript uses JSON numbers.
// Discard a bad sample without discarding the surrounding conversation.
type gravityCount int64

func (c *gravityCount) UnmarshalJSON(raw []byte) error {
	*c = -1
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		if v, err := n.Int64(); err == nil && v >= 0 && v <= math.MaxInt32 {
			*c = gravityCount(v)
		}
	}
	return nil
}

type gravityModelUsage struct {
	InputTokens, CacheReadTokens, OutputTokens, ThinkingOutputTokens *gravityCount
}

// Antigravity reports cache reads separately from the uncached input. Thinking
// is already part of the output, including when only a tool call was generated.
func (u gravityModelUsage) usage() *protocol.MessageTokenUsage {
	if u.InputTokens == nil || u.OutputTokens == nil || *u.InputTokens < 0 || *u.OutputTokens < 0 {
		return nil
	}
	input := int64(*u.InputTokens)
	if u.CacheReadTokens != nil {
		if *u.CacheReadTokens < 0 {
			return nil
		}
		input += int64(*u.CacheReadTokens)
	}
	total := input + int64(*u.OutputTokens)
	if total > math.MaxInt32 {
		return nil
	}
	result := &protocol.MessageTokenUsage{
		TotalTokenCount:         total,
		InputTokenCount:         &input,
		UncachedInputTokenCount: (*int64)(u.InputTokens),
		CachedInputTokenCount:   (*int64)(u.CacheReadTokens),
		OutputTokenCount:        (*int64)(u.OutputTokens),
	}
	if n := u.ThinkingOutputTokens; n != nil && *n >= 0 && *n <= *u.OutputTokens {
		result.ReasoningTokenCount = (*int64)(n)
	}
	return result
}

func (s *gravityStep) messageInfo(m *protocol.Message, models gravityModelData) {
	if choice, ok := models.current(s.Metadata.GeneratorModel); ok && len(choice.name) <= 256 {
		m.ModelName = choice.name
	}
	usage := s.Metadata.ModelUsage.usage()
	if usage == nil {
		return
	}
	created, finished := s.Metadata.CreatedAt, s.Metadata.FinishedGeneratingAt
	if !created.IsZero() && finished.After(created) && finished.Sub(created) >= time.Millisecond {
		duration := finished.Sub(created).Milliseconds()
		usage.GenerationDurationMs = &duration
	}
	m.TokenUsage = usage
}

func gravityOccupancy(steps []gravityStep) *float64 {
	for i := len(steps) - 1; i >= 0; i-- {
		step := &steps[i]
		if step.PlannerResponse == nil && step.Metadata.ModelUsage.InputTokens == nil {
			continue
		}
		if u := step.Metadata.ModelUsage.usage(); u != nil && u.TotalTokenCount > 0 {
			n := float64(u.TotalTokenCount)
			return &n
		}
		return nil
	}
	return nil
}
