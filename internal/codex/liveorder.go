package codex

import (
	"github.com/newo-ether/filo/internal/protocol"
	"sort"
)

// Completion can arrive after later items. Use the start order only for
// observed assistant slots. Never reorder input or cross a steering boundary.
func orderLiveItems(page []protocol.Message, turn string, positions map[string]int) []protocol.Message {
	out := append([]protocol.Message(nil), page...)
	var slots []int
	flush := func() {
		if len(slots) > 1 {
			sorted := make([]protocol.Message, len(slots))
			for i, index := range slots {
				sorted[i] = out[index]
			}
			sort.SliceStable(sorted, func(i, j int) bool { return positions[sorted[i].ID] < positions[sorted[j].ID] })
			for i, index := range slots {
				out[index] = sorted[i]
			}
		}
		slots = slots[:0]
	}
	for index, m := range out {
		if m.Role != "assistant" || m.TurnID != turn {
			flush()
			continue
		}
		if _, ok := positions[m.ID]; ok {
			slots = append(slots, index)
		}
	}
	flush()
	return out
}
