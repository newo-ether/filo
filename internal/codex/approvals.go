package codex

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/newo-ether/filo/internal/nativejson"
	"github.com/newo-ether/filo/internal/protocol"
)

const commandApproval = "item/commandExecution/requestApproval"
const fileApproval = "item/fileChange/requestApproval"

func NativeInteraction(method any) bool {
	return method == NativeQuestionMethod || method == commandApproval || method == fileApproval
}

// A daemon can replay the same pending item to a reconnected client with a new RPC
// handle. Correlate the item for notification purposes only. The answer still requires
// a freshly minted, connection-local nonce in questionInbox.add.
func noticeRef(method any, fields map[string]any) string {
	if nativejson.Text(fields["itemId"]) == "" || nativejson.Text(fields["turnId"]) == "" {
		return ""
	}
	digest := sha256.Sum256(executorEncode([]any{method, fields["turnId"], fields["itemId"], fields["approvalId"]}))
	return hex.EncodeToString(digest[:])
}

// Only the native method may classify an approval. A normal text question
// cannot opt into decision handling through its contents.
func nativePrompt(method any, fields map[string]any, changes ...map[string]any) *protocol.Question {
	if method == NativeQuestionMethod {
		p := readQuestion(fields)
		if p != nil {
			p.Approval = ""
			p.NoticeRef = noticeRef(method, fields)
		}
		return p
	}
	if !NativeInteraction(method) || nativejson.Text(fields["itemId"]) == "" || nativejson.Text(fields["turnId"]) == "" {
		return nil
	}
	// grantRoot requests session-long access and cannot be accepted once.
	if method == fileApproval && fields["grantRoot"] != nil {
		return nil
	}
	kind := "fileChange"
	if method == commandApproval {
		kind = "commandExecution"
	}
	cancelTurn := false
	if raw := fields["availableDecisions"]; raw != nil {
		options, ok := raw.([]any)
		if !ok {
			return nil
		}
		accept, deny, cancel := false, false, false
		for _, o := range options {
			accept = accept || o == "accept"
			deny = deny || o == "decline"
			cancel = cancel || o == "cancel"
		}
		if !accept || (!deny && !cancel) {
			return nil
		}
		cancelTurn = !deny && cancel
	}
	details := map[string]any{}
	for _, key := range []string{"command", "cwd", "reason", "changes", "networkApprovalContext", "additionalPermissions", "commandActions", "itemId"} {
		if v := fields[key]; v != nil {
			details[key] = v
		}
	}
	if method == fileApproval && len(changes) > 0 {
		if change := changes[0][nativejson.Text(fields["itemId"])]; change != nil {
			details["changes"] = change
		}
	}
	data := executorEncode(details)
	if len(data) > 24000 || len(details) < 2 {
		return nil
	}
	return &protocol.Question{NoticeRef: noticeRef(method, fields), Approval: kind, CancelTurn: cancelTurn, TurnID: nativejson.Text(fields["turnId"]), Questions: []protocol.QuestionItem{
		{ID: "decision", Header: kind, Question: string(data)},
	}}
}

// Retain only small pending file edits on this turn, keyed by native item id.
type approvalEdits map[string]any

func (e *approvalEdits) observe(method string, params map[string]any, turn string) {
	if method == "turn/started" || executorTerminalMethods[method] {
		*e = nil
		return
	}
	if turn == "" || params["turnId"] != turn {
		return
	}
	item, _ := nativejson.Fields(params["item"])
	if item["type"] != "fileChange" {
		return
	}
	id := nativejson.Text(item["id"])
	if method == "item/completed" {
		delete(*e, id)
		return
	}
	if id == "" || method != "item/started" || item["changes"] == nil || len(*e) >= 16 || len(executorEncode(item["changes"])) > 20000 {
		return
	}
	if *e == nil {
		*e = approvalEdits{}
	}
	(*e)[id] = item["changes"]
}
