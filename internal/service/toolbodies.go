package service

import (
	"github.com/newo-ether/filo/internal/protocol"
	"unicode/utf8"
)

// Called only after the full payload and revision have been admitted to the
// scoped cache. Do not mutate the cached activity through its shared pointer.
func previewToolBodies(page *protocol.ConversationPage) {
	for i, m := range page.Messages {
		if m.Activity == nil || m.Activity.Type != "tool" || i >= len(page.Nodes) || page.Nodes[i].ID != m.ID {
			continue
		}
		a := *m.Activity
		for _, field := range []*protocol.Optional[protocol.Text]{&a.Arguments, &a.Result} {
			if !field.Known || len(field.Value) <= 4096 {
				continue
			}
			end := 1024
			for end > 0 && !utf8.RuneStart(field.Value[end]) {
				end--
			}
			field.Value = field.Value[:end] + "…"
			a.Deferred = true
		}
		if a.Deferred {
			page.Messages[i].Activity = &a
		}
	}
}
