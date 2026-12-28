package service

import (
	"encoding/json"
	"strings"

	"github.com/newo-ether/filo/internal/protocol"
)

// A permission resource can refer to a directory or one of several targets.
// Never project a file operation without an exact, unique destination.
func (s gravityStep) approvalPreview(action, target string) *protocol.ApprovalTool {
	tool := s.Metadata.ToolCall
	var args map[string]any
	if len(tool.ArgumentsJSON) > 24000 || json.Unmarshal([]byte(tool.ArgumentsJSON), &args) != nil || strings.TrimSpace(target) == "" {
		return nil
	}
	if action == "command" && tool.Name == "run_command" && args["CommandLine"] == target {
		out := map[string]any{"command": target}
		for _, key := range []string{"Cwd", "WaitMsBeforeAsync", "Blocking", "Timeout", "ShellName", "RequestedSandboxPermissions", "Justification"} {
			if v, ok := args[key]; ok {
				out[key] = v
			}
		}
		if p := s.RequestedInteraction; p != nil && p.Permission != nil && p.Permission.ShellName != "" {
			out["shell"] = p.Permission.ShellName
		}
		return approvalPreview("shell_exec", out)
	}
	path, _ := args["Path"].(string)
	if other, ok := args["TargetFile"].(string); ok {
		if path != "" && path != other {
			return nil
		}
		path = other
	}
	if path != target {
		return nil
	}
	out := map[string]any{"path": path}
	for _, key := range []string{"Overwrite", "StartLine", "EndLine", "AllowMultiple", "IsArtifact", "TargetLintErrorIds"} {
		if v, ok := args[key]; ok {
			out[key] = v
		}
	}
	if desc, ok := args["Description"].(string); ok {
		out["description"] = desc
	}
	switch action {
	case "write", "write_file":
		if tool.Name == "write_file" || tool.Name == "write_to_file" {
			body, ok := args["Content"].(string)
			if tool.Name == "write_to_file" {
				body, ok = args["CodeContent"].(string)
			}
			if ok {
				out["content"] = body
				return approvalPreview("file_write", out)
			}
		}
	case "edit", "edit_file":
	default:
		return nil
	}
	if tool.Name != "replace_file_content" && tool.Name != "edit_file" {
		return nil
	}
	old, _ := args["TargetContent"].(string)
	change, ok := args["ReplacementContent"].(string)
	if old == "" || !ok {
		return nil
	}
	out["old_string"], out["new_string"] = old, change
	return approvalPreview("file_edit", out)
}
