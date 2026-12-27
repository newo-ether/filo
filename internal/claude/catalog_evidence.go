package claude

import "encoding/json"

// Missing counters in older host records are not evidence of an empty chat.
func emptyDesktopRecord(data []byte) bool {
	var record struct {
		CompletedTurns                    *int
		LatestUserFrameAt, LastTurnEdgeAt int64
		LastAssistantUUID                 string
		InterruptedAwaitingPerson         bool
	}
	return json.Unmarshal(data, &record) == nil && record.CompletedTurns != nil && *record.CompletedTurns == 0 &&
		record.LatestUserFrameAt == 0 && record.LastTurnEdgeAt == 0 && record.LastAssistantUUID == "" && !record.InterruptedAwaitingPerson
}

// The desktop engine reports prompt occupancy, including cached input. A
// cold transcript carries the prompt count but no negotiated model limit.
// Scan newest first; never cross a compaction or borrow an earlier result.
func (p *transcriptPage) observeOccupancy(row transcriptRecord, valid bool, id string) {
	if row.SessionID != id || row.IsSidechain || row.IsMeta || row.ParentToolUseID != "" ||
		(row.Entrypoint != "" && row.Entrypoint != "claude-desktop-3p") {
		return
	}
	if row.IsCompactSummary || row.Type == "system" && row.Subtype == "compact_boundary" {
		p.contextChecked = true
		return
	}
	if !valid || row.Type != "assistant" {
		return
	}
	p.contextChecked = true
	var usage struct {
		Input *int64 `json:"input_tokens"`
		Read  int64  `json:"cache_read_input_tokens"`
		Write int64  `json:"cache_creation_input_tokens"`
	}
	if json.Unmarshal(row.Message.Model, &p.contextModel) != nil || p.contextModel == "" ||
		json.Unmarshal(row.Message.Usage, &usage) != nil || usage.Input == nil {
		return
	}
	total := int64(0)
	for _, n := range []int64{*usage.Input, usage.Read, usage.Write} {
		if n < 0 || n > (1<<31)-1-total {
			return
		}
		total += n
	}
	count := float64(total)
	p.contextTokens = &count
}
