package claude

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

func mutationFixture(t *testing.T) (*Adapter, string, context.Context) {
	t.Helper()
	a, nonce, ctx := stopFixture(t)
	yes := true
	status, _ := bridgeCall(t, a, "push", envelope{SessionID: fixtureSession, Nonce: nonce, Sequence: 2,
		Events: []modEvent{{Kind: "snapshot", CanStop: &yes, CanInput: &yes, CanSettings: &yes}}})
	if status != http.StatusOK {
		t.Fatal("mutation snapshot refused")
	}
	return a, nonce, ctx
}

func mutationCommand(t *testing.T, a *Adapter, nonce string) modCommand {
	t.Helper()
	pendingStop(t, a)
	status, response := bridgeCall(t, a, "pull", envelope{SessionID: fixtureSession, Nonce: nonce})
	if status != http.StatusOK || len(response.Commands) != 1 {
		t.Fatal("mutation not delivered")
	}
	a.mu.Lock()
	command := a.registrations[fixtureSession].pending.command
	a.mu.Unlock()
	_, repeated := bridgeCall(t, a, "pull", envelope{SessionID: fixtureSession, Nonce: nonce})
	if len(repeated.Commands) != 0 {
		t.Fatal("mutation delivered twice")
	}
	return command
}

func mutationResult(t *testing.T, a *Adapter, nonce string, command modCommand) {
	t.Helper()
	status, _ := bridgeCall(t, a, "result", envelope{SessionID: fixtureSession, Nonce: nonce,
		Result: &modCommandResult{ID: command.ID, OK: true}})
	if status != http.StatusOK {
		t.Fatal("native result refused")
	}
}

func TestModInputNeedsAcceptedCallAndNewMatchingObservation(t *testing.T) {
	for _, observationFirst := range []bool{false, true} {
		t.Run(map[bool]string{true: "observation-first", false: "result-first"}[observationFirst], func(t *testing.T) {
			a, nonce, ctx := mutationFixture(t)
			done := make(chan protocol.SendReceipt, 1)
			go func() {
				receipt, err := a.Send(ctx, fixtureSession, "exact content", "client-input")
				if err != nil {
					receipt.State = "error"
				}
				done <- receipt
			}()
			command := mutationCommand(t, a, nonce)
			observe := func(text string, sequence uint64) {
				status, _ := bridgeCall(t, a, "push", envelope{SessionID: fixtureSession, Nonce: nonce, Sequence: sequence,
					Events: []modEvent{{Kind: "start", TurnID: "new-turn", Text: protocol.Text(text), ObservedCommand: command.ID}}})
				if status != http.StatusOK {
					t.Fatal("observation refused")
				}
			}
			observe("prefix exact content suffix", 3)
			a.mu.Lock()
			matched := a.registrations[fixtureSession].inputs[0].Matched
			a.mu.Unlock()
			if matched {
				t.Fatal("substring confirmed input")
			}
			if observationFirst {
				observe("exact content", 4)
				select {
				case <-done:
					t.Fatal("observation alone accepted input")
				default:
				}
				mutationResult(t, a, nonce, command)
			} else {
				mutationResult(t, a, nonce, command)
				receipt := <-done
				if receipt.Kind != "submitted_observed" || receipt.State != "submitted" {
					t.Fatalf("wrong submitted receipt: %+v", receipt)
				}
				observe("exact content", 4)
			}
			if observationFirst {
				receipt := <-done
				if receipt.State != "observed" || receipt.TurnID != "new-turn" {
					t.Fatalf("missing observed receipt: %+v", receipt)
				}
			}
			page, err := a.Read(ctx, fixtureSession, "", false, nil)
			if err != nil || len(page.InputReceipts) != 1 || page.InputReceipts[0].State != "observed" {
				t.Fatalf("missing retained receipt: %+v %v", page.InputReceipts, err)
			}
		})
	}
}

func TestModUnknownRuntimeSubmitsWithoutInventingIdle(t *testing.T) {
	a, nonce, ctx := mutationFixture(t)
	a.mu.Lock()
	r := a.registrations[fixtureSession]
	r.status, r.activeTurn = "unknown", ""
	a.mu.Unlock()
	done := make(chan protocol.SendReceipt, 1)
	failed := make(chan error, 1)
	go func() {
		receipt, err := a.Send(ctx, fixtureSession, "native queued prompt", "unknown-state-client")
		if err != nil {
			failed <- err
			return
		}
		done <- receipt
	}()
	deadline := time.Now().Add(time.Second)
	for {
		select {
		case err := <-failed:
			t.Fatalf("unknown native runtime refused supported input: %v", err)
		default:
		}
		a.mu.Lock()
		queued := a.registrations[fixtureSession].pending != nil
		a.mu.Unlock()
		if queued {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("native submission was not queued")
		}
		time.Sleep(time.Millisecond)
	}
	command := mutationCommand(t, a, nonce)
	if command.Operation != "send" || command.TurnID != "" {
		t.Fatalf("unknown state invented a native turn: %+v", command)
	}
	mutationResult(t, a, nonce, command)
	receipt := <-done
	page, err := a.Read(ctx, fixtureSession, "", false, nil)
	if err != nil || receipt.State != "submitted" || receipt.TurnID != "" ||
		page.Runtime.Status != "unknown" || page.Runtime.ActiveTurnID != nil {
		t.Fatalf("submission fabricated native idle or acceptance: %+v %+v %v", receipt, page.Runtime, err)
	}
	if _, _, err := a.queueMutation(ctx, fixtureSession, modCommand{Operation: "send", Text: "same client", ClientID: "unknown-state-client"}); err == nil {
		t.Fatal("a repeated client identity was submitted twice")
	}
	if pending, next, err := a.queueMutation(ctx, fixtureSession, modCommand{Operation: "send", Text: "queued after", ClientID: "new-client"}); err != nil {
		t.Fatalf("native queue refused a second prompt: %v", err)
	} else {
		a.mu.Lock()
		r := a.registrations[fixtureSession]
		r.inputs = r.inputs[:len(r.inputs)-1]
		a.mu.Unlock()
		a.releaseMutation(fixtureSession, next, pending)
	}
	status, _ := bridgeCall(t, a, "push", envelope{SessionID: fixtureSession, Nonce: nonce, Sequence: 3,
		Events: []modEvent{{Kind: "start", TurnID: "native-next-turn", Text: "native queued prompt", ObservedCommand: command.ID}}})
	page, err = a.Read(ctx, fixtureSession, "", false, nil)
	if status != http.StatusOK || err != nil || page.InputReceipts[0].State != "observed" ||
		page.InputReceipts[0].TurnID != "native-next-turn" || page.Runtime.Status != "active" {
		t.Fatalf("native turn did not resolve submission: %+v %v", page, err)
	}
}

func TestModUnknownInputAllowsNewClientAndNeverReplays(t *testing.T) {
	a, nonce, ctx := mutationFixture(t)
	cancelled, cancel := context.WithCancel(ctx)
	done := make(chan protocol.SendReceipt, 1)
	go func() {
		receipt, _ := a.Send(cancelled, fixtureSession, "unknown content", "unknown-client")
		done <- receipt
	}()
	_ = mutationCommand(t, a, nonce)
	cancel()
	if receipt := <-done; receipt.State != "unconfirmed" {
		t.Fatalf("unknown was promoted: %+v", receipt)
	}
	_, response := bridgeCall(t, a, "pull", envelope{SessionID: fixtureSession, Nonce: nonce})
	if len(response.Commands) != 0 {
		t.Fatal("unknown mutation replayed")
	}
	pending, next, err := a.queueMutation(ctx, fixtureSession, modCommand{Operation: "send", Text: "another content", ClientID: "different-client"})
	if err != nil {
		t.Fatalf("an unknown earlier input locked the composer: %v", err)
	}
	a.releaseMutation(fixtureSession, next, pending)
	if _, _, err := a.queueMutation(ctx, fixtureSession, modCommand{Operation: "send", Text: "unknown content", ClientID: "unknown-client"}); err == nil {
		t.Fatal("the unknown input itself was replayed")
	}
}

func TestModSettingsWaitForNextMatchingRequestAndReportActual(t *testing.T) {
	for _, actual := range []string{"low", "max"} {
		t.Run(actual, func(t *testing.T) {
			a, nonce, ctx := mutationFixture(t)
			access, err := a.Access(ctx, fixtureSession)
			if err != nil || access.Capabilities.Models || len(access.Capabilities.Settings) != 1 || access.Capabilities.Settings[0] != "effort" {
				t.Fatalf("request effort depends on model catalog: %+v %v", access, err)
			}
			done := make(chan error, 1)
			go func() {
				done <- a.UpdateSettings(ctx, fixtureSession, protocol.SessionSettings{Effort: protocol.Known("low")})
			}()
			command := mutationCommand(t, a, nonce)
			mutationResult(t, a, nonce, command)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			page, _ := a.Read(ctx, fixtureSession, "", false, nil)
			if page.Runtime.SettingsChange.State != "pending" {
				t.Fatal("ACK confirmed settings")
			}
			model := "sonnet"
			status, _ := bridgeCall(t, a, "push", envelope{SessionID: fixtureSession, Nonce: nonce, Sequence: 3,
				Events: []modEvent{{Kind: "request", TurnID: "wrong-turn", Model: &model, Effort: &actual, ObservedCommand: command.ID}}})
			page, _ = a.Read(ctx, fixtureSession, "", false, nil)
			if status != http.StatusOK || page.Runtime.SettingsChange.State != "pending" {
				t.Fatal("stale request confirmed settings")
			}
			status, _ = bridgeCall(t, a, "push", envelope{SessionID: fixtureSession, Nonce: nonce, Sequence: 4,
				Events: []modEvent{{Kind: "start", TurnID: "next-turn"}, {Kind: "request", TurnID: "next-turn", Model: &model, Effort: &actual, ObservedCommand: command.ID}}})
			if status != http.StatusOK {
				t.Fatal("request evidence refused")
			}
			page, _ = a.Read(ctx, fixtureSession, "", false, nil)
			expected := "confirmed"
			if actual != "low" {
				expected = "failed"
			}
			change := page.Runtime.SettingsChange
			if change.State != expected || change.ActualEffort != actual || change.ActualModel != model || change.TurnID != "next-turn" {
				t.Fatalf("wrong applied evidence: %+v", change)
			}
		})
	}
}

func TestModNativeRefusalIsBoundedAndNeverObserved(t *testing.T) {
	for _, test := range []struct {
		refusal string
		want    string
	}{
		{"append_read_only", "Claude native append refused: main is a conversation no plugin may shape"},
		{"append_unbound", "Claude native append refused: this session keeps no conversation to append to"},
		{"append_identity", "Claude native append refused: a uuid the engine did not mint"},
		{"append_shape", "Claude native append refused the user-note shape"},
		{"private arbitrary text", "Claude native input refused"},
	} {
		t.Run(test.refusal, func(t *testing.T) {
			a, nonce, ctx := mutationFixture(t)
			done := make(chan error, 1)
			go func() {
				_, err := a.Send(ctx, fixtureSession, "unique refused input", "refused-client")
				done <- err
			}()
			command := mutationCommand(t, a, nonce)
			status, _ := bridgeCall(t, a, "result", envelope{SessionID: fixtureSession, Nonce: nonce,
				Result: &modCommandResult{ID: command.ID, OK: false, Refusal: test.refusal}})
			if status != http.StatusOK {
				t.Fatal("native refusal result rejected")
			}
			if err := <-done; err == nil || err.Error() != test.want {
				t.Fatalf("wrong native refusal: %v", err)
			}
			page, err := a.Read(ctx, fixtureSession, "", false, nil)
			if err != nil || len(page.InputReceipts) != 1 || page.InputReceipts[0].State != "rejected" ||
				page.InputReceipts[0].MessageID != "" {
				t.Fatalf("refusal fabricated acceptance: %+v %v", page.InputReceipts, err)
			}
			_, response := bridgeCall(t, a, "pull", envelope{SessionID: fixtureSession, Nonce: nonce})
			if len(response.Commands) != 0 {
				t.Fatal("refused native command replayed")
			}
		})
	}
}

func TestModExactTurnContextDelivery(t *testing.T) {
	a, nonce, ctx := mutationFixture(t)
	a.mu.Lock()
	r := a.registrations[fixtureSession]
	r.status, r.activeTurn = "active", "active-turn"
	a.mu.Unlock()
	done := make(chan protocol.SendReceipt, 1)
	go func() {
		receipt, _ := a.Send(ctx, fixtureSession, "insert exact context", "context-client")
		done <- receipt
	}()
	command := mutationCommand(t, a, nonce)
	if command.TurnID != "active-turn" {
		t.Fatalf("input lost its exact native target: %+v", command)
	}
	mutationResult(t, a, nonce, command)
	if receipt := <-done; receipt.State != "submitted" || receipt.TurnID != "" || receipt.MessageID != "" {
		t.Fatalf("queue acknowledgement fabricated delivery or a message UUID: %+v", receipt)
	}
	page, _ := a.Read(ctx, fixtureSession, "", false, nil)
	if len(page.Queued) != 1 || page.Queued[0].ClientID != "context-client" || page.Queued[0].Text != "insert exact context" {
		t.Fatalf("accepted prompt is not shown as queued: %+v", page.Queued)
	}
	for sequence := uint64(3); sequence <= 4; sequence++ {
		// A repeated absorption cannot project the message twice.
		status, _ := bridgeCall(t, a, "push", envelope{SessionID: fixtureSession, Nonce: nonce, Sequence: sequence,
			Events: []modEvent{{Kind: "input", InputState: "absorbed", ObservedCommand: command.ID,
				Text: "insert exact context", TurnID: "active-turn"}}})
		if status != http.StatusOK {
			t.Fatal("native mid-turn absorption refused")
		}
	}
	page, err := a.Read(ctx, fixtureSession, "", false, nil)
	if err != nil || len(page.InputReceipts) != 1 || page.InputReceipts[0].State != "observed" ||
		page.InputReceipts[0].TurnID != "active-turn" || page.InputReceipts[0].MessageID != "" || len(page.Queued) != 0 {
		t.Fatalf("wrong mid-turn receipt: %+v %+v %v", page.InputReceipts, page.Queued, err)
	}
	var users []protocol.Message
	for _, message := range page.Messages {
		if message.Role == "user" {
			users = append(users, message)
		}
	}
	if len(users) != 1 || users[0].Text != "insert exact context" || users[0].TurnID != "active-turn" ||
		users[0].ClientID == nil || *users[0].ClientID != "context-client" || users[0].NativeID != "" {
		t.Fatalf("absorbed prompt was not projected once as the user's message: %+v", users)
	}
}

func TestModQueuedPromptStartingItsOwnTurnIsObserved(t *testing.T) {
	a, nonce, ctx := mutationFixture(t)
	a.mu.Lock()
	r := a.registrations[fixtureSession]
	r.status, r.activeTurn = "active", "running-turn"
	a.mu.Unlock()
	done := make(chan protocol.SendReceipt, 1)
	go func() { receipt, _ := a.Send(ctx, fixtureSession, "after this turn", "next-turn-client"); done <- receipt }()
	command := mutationCommand(t, a, nonce)
	mutationResult(t, a, nonce, command)
	<-done
	status, _ := bridgeCall(t, a, "push", envelope{SessionID: fixtureSession, Nonce: nonce, Sequence: 3,
		Events: []modEvent{{Kind: "complete", TurnID: "running-turn"}, {Kind: "start", TurnID: "queued-turn", Text: "after this turn"},
			{Kind: "input", InputState: "observed", ObservedCommand: command.ID, Text: "after this turn", TurnID: "queued-turn"}}})
	if status != http.StatusOK {
		t.Fatal("native next-turn observation refused")
	}
	page, _ := a.Read(ctx, fixtureSession, "", false, nil)
	if page.InputReceipts[0].State != "observed" || page.InputReceipts[0].TurnID != "queued-turn" || len(page.Queued) != 0 {
		t.Fatalf("next-turn prompt not observed: %+v %+v", page.InputReceipts, page.Queued)
	}
	for _, message := range page.Messages {
		if message.Role == "user" {
			t.Fatal("a prompt with its own native row was projected again")
		}
	}
}

func TestModContextTargetExpiryRejectsWithoutReplay(t *testing.T) {
	a, nonce, ctx := mutationFixture(t)
	a.mu.Lock()
	r := a.registrations[fixtureSession]
	r.status, r.activeTurn = "active", "expiring-turn"
	a.mu.Unlock()
	done := make(chan protocol.SendReceipt, 1)
	go func() {
		receipt, _ := a.Send(ctx, fixtureSession, "never attached", "expiry-client")
		done <- receipt
	}()
	command := mutationCommand(t, a, nonce)
	mutationResult(t, a, nonce, command)
	if receipt := <-done; receipt.State != "submitted" {
		t.Fatalf("missing queue receipt: %+v", receipt)
	}
	status, _ := bridgeCall(t, a, "push", envelope{SessionID: fixtureSession, Nonce: nonce, Sequence: 3,
		Events: []modEvent{{Kind: "input", InputState: "rejected", ObservedCommand: command.ID,
			Text: "never attached", TurnID: "expiring-turn"}}})
	if status != http.StatusOK {
		t.Fatal("native target expiry was refused")
	}
	page, _ := a.Read(ctx, fixtureSession, "", false, nil)
	if len(page.InputReceipts) != 1 || page.InputReceipts[0].State != "rejected" || page.InputReceipts[0].TurnID != "expiring-turn" {
		t.Fatalf("expiry did not settle the input: %+v", page.InputReceipts)
	}
	pending, nextNonce, err := a.queueMutation(ctx, fixtureSession, modCommand{Operation: "send", Text: "new idle input", ClientID: "next-client"})
	if err != nil {
		t.Fatalf("definite non-delivery permanently blocked later input: %v", err)
	}
	a.releaseMutation(fixtureSession, nextNonce, pending)
}

func TestModContextRejectionSurvivesLaterQueueAcknowledgement(t *testing.T) {
	a, nonce, ctx := mutationFixture(t)
	a.mu.Lock()
	r := a.registrations[fixtureSession]
	r.status, r.activeTurn = "active", "expiring-turn"
	a.mu.Unlock()
	done := make(chan error, 1)
	go func() {
		_, err := a.Send(ctx, fixtureSession, "never attached", "expiry-race-client")
		done <- err
	}()
	command := mutationCommand(t, a, nonce)
	status, _ := bridgeCall(t, a, "push", envelope{SessionID: fixtureSession, Nonce: nonce, Sequence: 3,
		Events: []modEvent{{Kind: "input", InputState: "rejected", ObservedCommand: command.ID,
			Text: "never attached", TurnID: "expiring-turn"}}})
	if status != http.StatusOK {
		t.Fatal("early native rejection refused")
	}
	mutationResult(t, a, nonce, command)
	if err := <-done; err == nil {
		t.Fatal("definite context rejection returned success")
	}
	page, _ := a.Read(ctx, fixtureSession, "", false, nil)
	if len(page.InputReceipts) != 1 || page.InputReceipts[0].State != "rejected" {
		t.Fatalf("queue acknowledgement erased native rejection: %+v", page.InputReceipts)
	}
}

func TestModInputDeliveryFieldsCannotLeakIntoOtherEvents(t *testing.T) {
	for _, event := range []modEvent{
		{Kind: "busy", ToolUseID: "native-tool"},
		{Kind: "complete", TurnID: "native-turn", InputState: "rejected"},
	} {
		if err := validateEvent(event); err == nil {
			t.Fatalf("input-only fields accepted on %s", event.Kind)
		}
	}
}

func TestModSubmittedPromptStaysQueuedUntilTheEngineTakesIt(t *testing.T) {
	a, nonce, ctx := mutationFixture(t)
	done := make(chan protocol.SendReceipt, 1)
	go func() { receipt, _ := a.Send(ctx, fixtureSession, "long queue", "queue-client"); done <- receipt }()
	command := mutationCommand(t, a, nonce)
	mutationResult(t, a, nonce, command)
	<-done
	now := a.now
	// Keep the registration lease alive; only the observed clock moves ahead
	// of the old delivery deadline that used to rewrite a queued submission.
	a.mu.Lock()
	a.registrations[fixtureSession].expires = now().Add(2 * time.Hour)
	a.mu.Unlock()
	a.now = func() time.Time { return now().Add(time.Hour) }
	page, err := a.Read(ctx, fixtureSession, "", false, nil)
	if err != nil {
		t.Fatalf("queued submission read failed: %v", err)
	}
	if len(page.InputReceipts) != 1 || page.InputReceipts[0].State != "submitted" || len(page.Queued) != 1 {
		t.Fatalf("a long native queue wait became unknown: %+v %+v", page.InputReceipts, page.Queued)
	}
}
