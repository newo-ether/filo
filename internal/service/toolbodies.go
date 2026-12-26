package service

import (
	"encoding/json"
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
			// A byte prefix of the JSON result loses the trailing exit code and
			// can expose raw JSON as a failure label. Keep output in the detail cache.
			if field == &a.Result && a.ToolName == "execute_shell_command" {
				var summary struct {
					Code *int64 `json:"exit_code"`
				}
				if json.Unmarshal([]byte(field.Value), &summary) == nil && summary.Code != nil {
					body, _ := json.Marshal(summary)
					field.Value = protocol.Text(body)
				} else {
					field.Value = ""
				}
				a.Deferred = true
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
