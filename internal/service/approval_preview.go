package service

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/newo-ether/filo/internal/protocol"
)

// The preview is optional. Preserve the original question and native controls
// when an owner gives only a resource name, an unknown shape or a huge edit.
func approvalPreview(name string, args map[string]any) *protocol.ApprovalTool {
	body, err := json.Marshal(args)
	if name == "" || len(args) == 0 || err != nil || len(body) > 24000 {
		return nil
	}
	return &protocol.ApprovalTool{Name: name, Arguments: body}
}

func approvalPath(dir, path string) string {
	if path == "" {
		return ""
	}
	if !filepath.IsAbs(path) && filepath.IsAbs(dir) {
		path = filepath.Join(dir, path)
	}
	return filepath.Clean(path)
}

// OpenCode groups Write and Edit under the same permission. A resource name
// or the most recent running call is not enough to choose an action.
func (perm codePermission) preview(dir string, messages []openCodeMessage) *protocol.ApprovalTool {
	src := perm.Source
	if src.Type != "tool" || src.ID == "" || src.MessageID == "" || len(messages) > 50 || len(perm.Resources) != 1 {
		return nil
	}
	var tool *protocol.ApprovalTool
	found := false
	for _, message := range messages {
		if message.ID != src.MessageID || message.Type != "assistant" {
			continue
		}
		for _, part := range message.Content {
			if part.ID != src.ID || part.Type != "tool" {
				continue
			}
			if found || (part.State.Status != "running" && part.State.Status != "pending") {
				return nil
			}
			found = true
			tool = perm.previewCall(dir, part.Name, part.State.Input)
		}
	}
	return tool
}

func (perm codePermission) previewCall(dir, name string, input json.RawMessage) *protocol.ApprovalTool {
	if len(perm.Resources) != 1 {
		return nil
	}
	var args struct {
		Path, Description, Command    string
		Content, OldString, NewString *string
		ReplaceAll                    bool
	}
	if len(input) > 24000 || json.Unmarshal(input, &args) != nil {
		return nil
	}
	if perm.Message != "" && perm.Message != args.Description {
		if args.Description != "" {
			args.Description += "\n"
		}
		args.Description += perm.Message
	}
	resource := perm.Resources[0]
	if resource == "" {
		return nil
	}
	if name == "bash" && perm.Action == "bash" && resource == args.Command {
		return approvalPreview("shell_exec", map[string]any{"command": args.Command, "description": args.Description})
	}
	if (perm.Action != "edit" && perm.Action != "write") || strings.TrimSpace(args.Path) == "" ||
		approvalPath(dir, args.Path) != approvalPath(dir, resource) {
		return nil
	}
	switch name {
	case "write":
		if args.Content != nil {
			return approvalPreview("file_write", map[string]any{"path": args.Path, "content": *args.Content, "description": args.Description})
		}
	case "edit":
		if args.OldString != nil && args.NewString != nil {
			return approvalPreview("file_edit", map[string]any{"path": args.Path, "old_string": *args.OldString, "new_string": *args.NewString, "replace_all": args.ReplaceAll, "description": args.Description})
		}
	}
	return nil
}
