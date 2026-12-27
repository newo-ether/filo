package service

import (
	"encoding/json"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

func TestGravityCachedResponseUsage(t *testing.T) {
	const raw = `[
      {"userInput":{"userResponse":"run"}},
      {"metadata":{"createdAt":"2026-01-01T00:00:00Z","finishedGeneratingAt":"2026-01-01T00:00:00.543Z",
        "generatorModel":"placeholder","modelUsage":{"inputTokens":"198","cacheReadTokens":"16000","outputTokens":7,"thinkingOutputTokens":"2","responseOutputTokens":"5"}},
       "plannerResponse":{"response":"done"}}
    ]`
	var steps []gravityStep
	if err := json.Unmarshal([]byte(raw), &steps); err != nil {
		t.Fatal(err)
	}
	var page protocol.ConversationPage
	models := gravityModelData{ClientModelConfigs: []gravityModelConfig{{"Selected (High)", "selected-high", gravityModelAlias{"placeholder"}}}}
	projectGravity(&page, gravityRow{id: "owner"}, 0, steps, models)
	if n := gravityOccupancy(steps); n == nil || *n != 16205 {
		t.Fatal("cached input missing from occupancy")
	}
	if len(page.Messages) != 2 || page.Messages[0].TokenUsage != nil {
		t.Fatal("wrong owner")
	}
	m := page.Messages[1]
	u := m.TokenUsage
	if m.ModelName != "Selected" || u == nil || u.TotalTokenCount != 16205 {
		t.Fatalf("incorrect response info: %+v", m)
	}
	for name, c := range map[string]struct {
		value *int64
		want  int64
	}{
		"input":     {u.InputTokenCount, 16198},
		"uncached":  {u.UncachedInputTokenCount, 198},
		"cached":    {u.CachedInputTokenCount, 16000},
		"output":    {u.OutputTokenCount, 7},
		"reasoning": {u.ReasoningTokenCount, 2},
		"duration":  {u.GenerationDurationMs, 543},
	} {
		if c.value == nil || *c.value != c.want {
			t.Errorf("missing or incorrect %s", name)
		}
	}
}

func TestGravityUsageRejectsBadCountersWithoutLosingText(t *testing.T) {
	for _, value := range []string{"-1", "0.5", "2147483647", "1e80", `"bad"`, "false", "{}"} {
		var steps []gravityStep
		raw := `[{"metadata":{"modelUsage":{"inputTokens":"200","outputTokens":10}}},
     {"plannerResponse":{"response":"visible"},"metadata":{"modelUsage":{"inputTokens":10,"outputTokens":2,"cacheReadTokens":` + value + `}}}]`
		if err := json.Unmarshal([]byte(raw), &steps); err != nil {
			t.Fatal(err)
		}
		var page protocol.ConversationPage
		projectGravity(&page, gravityRow{id: "owner"}, 0, steps, gravityModelData{})
		if n := gravityOccupancy(steps); n != nil || len(page.Messages) != 1 || page.Messages[0].TokenUsage != nil {
			t.Fatalf("%s: malformed usage changed content or exposed stale values", value)
		}
	}
}

func TestGravityUsagePreservesZeroAndMissing(t *testing.T) {
	var u gravityModelUsage
	if err := json.Unmarshal([]byte(`{"inputTokens":"8","outputTokens":0}`), &u); err != nil {
		t.Fatal(err)
	}
	got := u.usage()
	if got == nil || got.TotalTokenCount != 8 || got.CachedInputTokenCount != nil || got.OutputTokenCount == nil || *got.OutputTokenCount != 0 || got.ReasoningTokenCount != nil {
		t.Fatal("missing metadata became zero or an explicit zero was dropped")
	}
	if err := json.Unmarshal([]byte(`{"cacheReadTokens":"0","thinkingOutputTokens":"21"}`), &u); err != nil {
		t.Fatal(err)
	}
	got = u.usage()
	if got == nil || got.TotalTokenCount != 8 || got.CachedInputTokenCount == nil || *got.CachedInputTokenCount != 0 || got.ReasoningTokenCount != nil {
		t.Fatal("invalid reasoning must not affect the reported output")
	}
}
