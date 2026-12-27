package service

import (
	"encoding/json"
	"unicode/utf8"

	"github.com/newo-ether/filo/internal/protocol"
)

// Called only after the full payload and revision have been admitted to the
// scoped cache. Do not mutate the cached activity through its shared pointer.
func previewToolBodies(page *protocol.ConversationPage, nativeTools bool) {
	for i, m := range page.Messages {
		if m.Activity == nil || m.Activity.Type != "tool" || i >= len(page.Nodes) || page.Nodes[i].ID != m.ID {
			continue
		}
		a := *m.Activity
		// Native text, structured output and provider-facing result may differ. Keep the
		// full versions under the original revision and fetch them together on demand.
		if a.ResultText != nil && len(*a.ResultText) > 4096 {
			a.ResultText = nil
			a.Deferred = true
		}
		if a.StructuredResult != nil && len(*a.StructuredResult) > 4096 {
			a.StructuredResult = resultSummary(*a.StructuredResult)
			a.Deferred = true
		}
		for _, field := range []*protocol.Optional[protocol.Text]{&a.Arguments, &a.Result} {
			if !field.Known || len(field.Value) <= 4096 {
				continue
			}
			if nativeTools && field == &a.Result && a.ToolName != "execute_shell_command" {
				if brief := resultSummary(field.Value); brief != nil {
					field.Value = *brief
					a.Deferred = true
					continue
				}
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

// A deferred tool must still have an accurate status. Preserve bounded scalar
// summary fields, including those inside a job's result envelope. This is
// display-only and does not replace arguments or results in the payload cache.
func resultSummary(value protocol.Text) *protocol.Text {
	if len(value) == 0 || value[0] != '{' {
		return nil
	}
	var record map[string]json.RawMessage
	if err := json.Unmarshal([]byte(value), &record); err != nil {
		return nil
	}
	selectFields := func(item map[string]json.RawMessage) map[string]json.RawMessage {
		fields := make(map[string]json.RawMessage)
		for _, key := range []string{"server", "exit_code", "exitCode", "state", "job_id", "background", "timed_out",
			"error", "message", "failed", "provider", "ok", "type", "path", "status", "bytes", "count", "outcome", "total"} {
			raw := item[key]
			if len(raw) > 0 && len(raw) <= 384 && raw[0] != '{' && raw[0] != '[' {
				fields[key] = raw
			}
		}
		return fields
	}
	brief := selectFields(record)
	var nested map[string]json.RawMessage
	if json.Unmarshal(record["result"], &nested) == nil {
		if child := selectFields(nested); len(child) != 0 {
			brief["result"], _ = json.Marshal(child)
		}
	}
	if len(brief) == 0 {
		return nil
	}
	data, err := json.Marshal(brief)
	if err != nil || len(data) > 4096 {
		return nil
	}
	text := protocol.Text(data)
	return &text
}
