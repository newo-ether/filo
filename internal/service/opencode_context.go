package service

import (
	"context"
	"net/url"
	"time"
)

type codeUsage struct {
	Input, Output, Reasoning float64
	Cache                    struct{ Read, Write float64 }
}

func (u *codeUsage) total() float64 {
	if u == nil {
		return 0
	}
	var sum float64
	for _, bucket := range []float64{u.Input, u.Output, u.Reasoning, u.Cache.Read, u.Cache.Write} {
		if !meterNumber(bucket) {
			return 0
		}
		sum += bucket
	}
	return sum
}

// Native sessions have no blank flag. A busy/idle transition or billed
// tokens prove activity. For ambiguous rows read one message, never hide a
// failed lookup or an incomplete page. A draft can already have a custom name.
func (p *openCodeProvider) blankSession(ctx context.Context, row openCodeSession) bool {
	// OpenCode CLI (including elevated Windows terminals) only receives
	// rows from the current TUI route. A message probe cannot prove ownership.
	if p.terminal() {
		return false
	}
	if row.Time.Busy != 0 || row.Time.Idle != 0 || row.Tokens.total() > 0 {
		return false
	}
	var head openCodePage[struct{ ID string }]
	path := "session/" + url.PathEscape(row.ID) + "/message?limit=1&order=desc"
	err := p.request(ctx, path, nil, &head)
	return err == nil && head.Data != nil && len(head.Data) == 0 && head.Cursor != nil && head.Cursor.Next == nil
}

// Messages arrive newest first. OpenCode's meter counts all five disjoint
// buckets of the last assistant sample. A completed compaction invalidates
// that measurement. A session's total includes earlier, overlapping prompts.
func (p *openCodeProvider) contextMeter(ctx context.Context, row openCodeSession, messages []openCodeMessage) *nativeContext {
	var total float64
	ref := row.Model
	for _, message := range messages {
		if message.Type == "compaction" && message.Status == "completed" {
			return nil
		}
		if message.Type != "assistant" {
			continue
		}
		if n := message.Tokens.total(); n > 0 {
			total = n
			if ref.key() == "" {
				ref = message.Model
			}
			break
		}
	}
	if total == 0 {
		return nil
	}
	meter := &nativeContext{Tokens: &total}
	if ref.key() == "" {
		return meter
	}
	path := "model"
	if p.terminal() {
		// Each attached TUI may have its own workspace model registry.
		path = "session/" + url.PathEscape(row.ID) + "/model"
	}
	probe, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var models struct{ Data []codeModel }
	if p.request(probe, path, nil, &models) != nil {
		return meter
	}
	for _, m := range models.Data {
		if m.ID == ref.ID && m.ProviderID == ref.ProviderID && m.Limit.Context > 0 {
			meter.Window = float64(m.Limit.Context)
			break
		}
	}
	return meter
}
