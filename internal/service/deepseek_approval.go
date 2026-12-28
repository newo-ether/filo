package service

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/newo-ether/filo/internal/protocol"
)

// Cordis names the call being decided but deliberately omits its arguments.
// Only the outstanding call in this session's current page may supply them.
func (page harnessPage) approvalPreview(q *harnessQuestion, turn string) *protocol.ApprovalTool {
	if q == nil || !q.Approval || q.CallID == "" || q.ToolName == "" || turn == "" {
		return nil
	}
	var candidate *protocol.ApprovalTool
	matched := false
	for _, record := range page.Records {
		e := record.Event
		if record.Type != "event" {
			continue
		}
		switch e.Type {
		case "turn/start", "turn/end":
			candidate = nil
		case "tool/call", "tool/result":
			var event struct {
				Turn                    int
				CallID, Name, Arguments string
				Message                 struct{ ToolCallID string }
			}
			if json.Unmarshal(e.Data, &event) != nil {
				return nil
			}
			if e.Type == "tool/result" {
				if event.Message.ToolCallID == q.CallID {
					return nil
				}
				continue
			}
			if event.CallID != q.CallID {
				continue
			}
			if matched || event.Name != q.ToolName || event.Turn > 0 && strconv.Itoa(event.Turn) != turn {
				return nil
			}
			matched = true
			candidate = q.previewCall(event.Arguments)
		}
	}
	return candidate
}

func (q harnessQuestion) previewCall(raw string) *protocol.ApprovalTool {
	var fields map[string]any
	if len(raw) > 24000 || json.Unmarshal([]byte(raw), &fields) != nil || fields == nil {
		return nil
	}
	args := map[string]any{}
	if reason, ok := strings.CutPrefix(q.Detail, q.ToolName+"\n"); ok {
		args["reason"] = reason
	}
	switch q.ToolName {
	case "bash", "pwsh":
		command, _ := fields["command"].(string)
		if strings.TrimSpace(command) == "" {
			return nil
		}
		for _, key := range []string{"command", "description", "cwd", "workdir", "timeout", "timeout_ms", "run_in_background", "background", "host", "exec_host"} {
			if v, ok := fields[key]; ok {
				args[key] = v
			}
		}
		args["shell"] = q.ToolName
		return approvalPreview("shell_exec", args)
	case "write", "edit":
		args["path"] = fields["file_path"]
	case "str_replace_editor":
		args["path"] = fields["path"]
		switch fields["command"] {
		case "create":
			fields["content"] = fields["file_text"]
		case "str_replace":
			fields["old_string"], fields["new_string"] = fields["old_str"], fields["new_str"]
		default:
			return nil
		}
	default:
		return nil
	}
	path, _ := args["path"].(string)
	if strings.TrimSpace(path) == "" {
		return nil
	}
	if q.ToolName == "write" || q.ToolName == "str_replace_editor" && fields["command"] == "create" {
		content, ok := fields["content"].(string)
		if !ok {
			return nil
		}
		args["content"] = content
		return approvalPreview("file_write", args)
	}
	old, _ := fields["old_string"].(string)
	change, ok := fields["new_string"].(string)
	if old == "" || !ok {
		return nil
	}
	args["old_string"], args["new_string"] = old, change
	if flag, ok := fields["replace_all"]; ok {
		args["replace_all"] = flag
	}
	return approvalPreview("file_edit", args)
}
