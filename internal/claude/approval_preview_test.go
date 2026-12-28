package claude

import (
	"encoding/json"
	"github.com/newo-ether/filo/internal/protocol"
	"testing"
)

func TestClaudeCommandBoundaryKeepsJSONAndUnicodeInsideCommand(t *testing.T) {
	cmd := "echo 你好\n{\"test\":true}"
	q := protocol.NewApproval("r", "t", "commandExecution", "Bash\n"+cmd+"\n"+`{"description":"why","timeout":12}`)
	attachCommandPreview(q, 0)
	if q.ApprovalTool != nil {
		t.Fatal("guessed old command")
	}
	attachCommandPreview(q, len(cmd))
	var args struct {
		Command, Shell, Description string
		Timeout                     int
	}
	if q.ApprovalTool == nil || json.Unmarshal(q.ApprovalTool.Arguments, &args) != nil || args.Command != cmd || args.Description != "why" || args.Timeout != 12 || args.Shell != "Bash" {
		t.Fatalf("incomplete command %#v", args)
	}
}
