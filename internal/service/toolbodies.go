package service

import (
	"bytes"
	"encoding/json"
	"strings"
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
		nativeTool := ""
		if nativeTools {
			nativeTool = a.ToolName
		}
		// Native text, structured output and provider-facing result may differ. Keep the
		// full versions under the original revision and fetch them together on demand.
		if a.ResultText != nil && len(*a.ResultText) > 4096 {
			a.ResultText = nil
			a.Deferred = true
		}
		if a.StructuredResult != nil && len(*a.StructuredResult) > 4096 {
			a.StructuredResult = resultSummary(*a.StructuredResult, nativeTool)
			a.Deferred = true
		}
		for _, field := range []*protocol.Optional[protocol.Text]{&a.Arguments, &a.Result} {
			if !field.Known || len(field.Value) <= 4096 {
				continue
			}
			if nativeTools && field == &a.Result && a.ToolName != "execute_shell_command" {
				if brief := resultSummary(field.Value, nativeTool); brief != nil {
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

// Preserve bounded status fields, including those in a job's result envelope.
// Only Agora Desktop has native tool summaries. Other sources keep their
// existing scalar projection.
func resultSummary(value protocol.Text, nativeTool string) *protocol.Text {
	if nativeTool != "" {
		value = protocol.Text(strings.TrimLeft(string(value), " \t\r\n"))
	}
	if len(value) == 0 || value[0] != '{' {
		return nil
	}
	var record map[string]json.RawMessage
	if err := json.Unmarshal([]byte(value), &record); err != nil {
		return nil
	}
	var nested map[string]json.RawMessage
	_ = json.Unmarshal(record["result"], &nested)
	encode := func(tool string) []byte {
		brief := summaryFields(record, tool)
		if child := summaryFields(nested, tool); len(child) != 0 {
			brief["result"] = child
		}
		if len(brief) == 0 {
			return nil
		}
		data, _ := json.Marshal(brief)
		return data
	}
	data := encode(nativeTool)
	if len(data) > 4096 && nativeTool != "" {
		// Optional counts and labels must never evict an existing status.
		data = encode("")
	}
	if len(data) == 0 || len(data) > 4096 {
		return nil
	}
	text := protocol.Text(data)
	return &text
}

func summaryFields(item map[string]json.RawMessage, tool string) map[string]any {
	if len(item) == 0 {
		return nil
	}
	fields := make(map[string]any)
	keep := func(keys ...string) {
		for _, key := range keys {
			raw := item[key]
			if len(raw) > 0 && len(raw) <= 384 && raw[0] != '{' && raw[0] != '[' {
				fields[key] = raw
			}
		}
	}
	keep("server", "exit_code", "exitCode", "state", "job_id", "background", "timed_out",
		"error", "message", "failed", "provider", "ok", "type", "path", "status", "bytes", "count", "outcome", "total")
	if tool == "" {
		return fields
	}
	keep("returned", "questions", "answered")
	switch tool {
	case "conversation_read", "read_conversation":
		keep("title")
	case "ask_user":
		keep("delivery")
	}
	sizes := make(map[string]int)
	for _, key := range []string{"results", "matches", "files", "messages", "conversations", "tasks", "jobs", "devices", "servers", "tools", "answers"} {
		raw := item[key]
		if len(raw) == 0 || raw[0] != '[' {
			continue
		}
		size, answered := previewArrayCounts(raw, key == "answers")
		sizes[key] = size
		if key == "answers" {
			fields["_previewAnsweredCount"] = answered
		}
	}
	if len(sizes) != 0 {
		fields["_previewArraySizes"] = sizes
	}
	return fields
}

// The enclosing object has already been validated. Stream one member at a
// time so a large result does not require a slice of all decoded values.
func previewArrayCounts(raw json.RawMessage, answers bool) (size, answered int) {
	d := json.NewDecoder(bytes.NewReader(raw))
	_, _ = d.Token()
	var element json.RawMessage
	var entry map[string]json.RawMessage
	for d.More() {
		if d.Decode(&element) != nil {
			break
		}
		size++
		if answers && element[0] == '{' {
			clear(entry)
			if json.Unmarshal(element, &entry) == nil && string(entry["answered"]) == "true" {
				answered++
			}
		}
	}
	return size, answered
}
