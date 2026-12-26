package claude

import (
	"context"
	"github.com/newo-ether/filo/internal/protocol"
	"net/http"
	"testing"
)

const permissionID = "ac123456-def0-4178-a322-a1d2e3f40001"

func approvalInput(decision string) map[string]any {
	return map[string]any{"requestId": permissionID, "turnId": "native-turn", "answers": map[string][]string{"decision": {decision}}}
}
func approvalFixture(t *testing.T) (*Adapter, string, context.Context) {
	t.Helper()
	a, nonce, ctx := mutationFixture(t)
	q := &modApproval{ID: permissionID, TurnID: "native-turn", Kind: "fileChange", Summary: "Write sample.txt"}
	status, _ := bridgeCall(t, a, "push", envelope{SessionID: fixtureSession, Nonce: nonce, Sequence: 3, Events: []modEvent{{Kind: "snapshot", Approval: q}}})
	if status != http.StatusOK {
		t.Fatal("approval refused")
	}
	return a, nonce, ctx
}
func TestModApprovalRequiresCurrentRequestAndAllowsOnce(t *testing.T) {
	for _, choice := range []string{"allow-once", "deny"} {
		t.Run(choice, func(t *testing.T) {
			a, nonce, ctx := approvalFixture(t)
			page, err := a.Read(ctx, fixtureSession, "", false, nil)
			if err != nil || page.Runtime.Question == nil || page.Runtime.Question.ID != permissionID || page.Runtime.Question.Approval != "fileChange" || !page.Access.Capabilities.Controls.Answer {
				t.Fatalf("missing request: %v", err)
			}
			status, err := a.Statuses(ctx, []string{fixtureSession})
			if err != nil || len(status) != 1 || status[0].RequestID != permissionID || !status[0].Approval {
				t.Fatalf("request status %v %v", status, err)
			}
			input := approvalInput(choice)
			if a.Answer(protocol.WithAccessBinding(ctx, "old"), fixtureSession, input) == nil {
				t.Fatal("stale owner")
			}
			for k, v := range map[string]any{"turnId": "other-turn", "requestId": "stale", "answers": map[string][]string{"decision": {"allow-always"}}} {
				bad := approvalInput(choice)
				bad[k] = v
				if a.Answer(ctx, fixtureSession, bad) == nil {
					t.Fatal("invalid answer accepted")
				}
			}
			done := make(chan error, 1)
			go func() { done <- a.Answer(ctx, fixtureSession, input) }()
			cmd := mutationCommand(t, a, nonce)
			if cmd.Operation != "answer" || cmd.RequestID != permissionID || cmd.TurnID != "native-turn" || cmd.Decision != choice {
				t.Fatal("wrong command")
			}
			if a.Answer(ctx, fixtureSession, input) == nil {
				t.Fatal("duplicated pending answer")
			}
			mutationResult(t, a, nonce, cmd)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if a.Answer(ctx, fixtureSession, input) == nil {
				t.Fatal("answer replay")
			}
			page, err = a.Read(ctx, fixtureSession, "", false, nil)
			if err != nil || page.Runtime.Question != nil || page.Access.Capabilities.Controls.Answer {
				t.Fatalf("lingering prompt: %v", err)
			}
		})
	}
}
func TestModApprovalNativeDismissalRevokesQueuedAnswer(t *testing.T) {
	for _, event := range []modEvent{{Kind: "snapshot"}, {Kind: "complete", TurnID: "native-turn"}, {Kind: "start", TurnID: "new-turn"}, {Kind: "gap", Dropped: true}} {
		t.Run(event.Kind, func(t *testing.T) {
			a, nonce, ctx := approvalFixture(t)
			done := make(chan error, 1)
			go func() { done <- a.Answer(ctx, fixtureSession, approvalInput("allow-once")) }()
			pendingStop(t, a)
			status, _ := bridgeCall(t, a, "push", envelope{SessionID: fixtureSession, Nonce: nonce, Sequence: 4, Events: []modEvent{event}})
			if status != http.StatusOK {
				t.Fatal("native event refused")
			}
			_, pulled := bridgeCall(t, a, "pull", envelope{SessionID: fixtureSession, Nonce: nonce})
			if len(pulled.Commands) > 0 || <-done == nil || ctx.Err() != nil {
				t.Fatal("stale approval delivered or expired instead of cleared")
			}
		})
	}
}
