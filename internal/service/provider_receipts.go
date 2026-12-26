package service

import "github.com/newo-ether/filo/internal/protocol"

func validInputReceipt(r protocol.SendReceipt, clientID string, supportsQueue bool) bool {
	if r.ClientID != clientID || clientID == "" || len(r.TurnID) > 1024 || len(r.MessageID) > 1024 {
		return false
	}
	if r.Kind == "" {
		return r.State == "" && r.TurnID != ""
	}
	return supportsQueue && r.Kind == "submitted_observed" &&
		(r.State == "submitted" || r.State == "unconfirmed" ||
			r.State == "observed" && (r.TurnID != "" || r.MessageID != ""))
}

// A queue ID and an eventual turn ID are separate native identities. Link
// them only via a client ID actually echoed by that owner. Do not infer by text.
func projectInputReceipts(page *protocol.ConversationPage) {
	if len(page.InputReceipts) > 0 {
		return
	}
	seen := make(map[string]int)
	add := func(r protocol.InputReceipt) {
		if !uuidPattern.MatchString(r.ClientID) || r.MessageID == "" || len(r.TurnID) > 1024 || len(r.MessageID) > 1024 {
			return
		}
		r.Kind = "submitted_observed"
		if i, ok := seen[r.ClientID]; ok {
			if page.InputReceipts[i].State == "submitted" && r.State == "observed" {
				page.InputReceipts[i] = r
			}
			return
		}
		if len(seen) < 128 {
			seen[r.ClientID] = len(page.InputReceipts)
			page.InputReceipts = append(page.InputReceipts, r)
		}
	}
	// Give current input space even when the native page includes years
	// of history. A committed message wins during a queue-to-run handoff.
	for i := len(page.Queued) - 1; i >= 0; i-- {
		q := page.Queued[i]
		add(protocol.InputReceipt{State: "submitted", ClientID: q.ClientID, MessageID: q.ID})
	}
	for i := len(page.Messages) - 1; i >= 0; i-- {
		m := page.Messages[i]
		if m.Role == "user" && m.ClientID != nil {
			add(protocol.InputReceipt{State: "observed", ClientID: *m.ClientID, TurnID: m.TurnID, MessageID: m.ID})
		}
	}
}
