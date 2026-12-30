package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"path/filepath"

	"github.com/newo-ether/filo/internal/protocol"
)

func agoraCapabilities() protocol.AdapterCapabilities {
	return protocol.AdapterCapabilities{History: true, HistoryMode: "complete", Live: true, LazyMessages: true,
		Create: true, Uploads: true, IdleSend: true, ActiveSend: "native-steer", Stop: true, Rename: true, Models: true, Settings: []string{"model", "effort", "serviceTier"},
		Controls: &protocol.SessionControls{Compact: true, Answer: true, MessageActions: true, Composer: true}}
}

type agoraProvider struct {
	keyPath string
	dial    func(context.Context, string) (net.Conn, error)
}

func openAgora(_ string) snapshotProvider {
	return &agoraProvider{filepath.Join(localDataDir(), "AgoraDesktop", "filo-remote.key"), dialNativePipe}
}

func (p *agoraProvider) Scope(ctx context.Context) (string, error) {
	var info struct{ Version int }
	scope, err := p.call(ctx, map[string]any{"op": "info"}, &info)
	if err != nil || info.Version != 1 {
		return "", errors.New("Agora Desktop remote is unavailable")
	}
	return scope, nil
}
func (p *agoraProvider) call(ctx context.Context, command map[string]any, out any) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	key, err := readBridgeKey(p.keyPath)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(key)
	fingerprint := hex.EncodeToString(hash[:])
	scope := providerIdentity("agora-desktop", fingerprint)
	if expected := protocol.NativeScopeID(ctx); expected != "" && expected != scope {
		return "", sourceAccessChanged()
	}
	if err := bridgeCall(ctx, p.dial, "agora-filo-"+fingerprint, key, command, out); err != nil {
		return "", err
	}
	return scope, nil
}

func (p *agoraProvider) Catalog(ctx context.Context, cursor string) (v protocol.SessionPage, err error) {
	_, err = p.call(ctx, map[string]any{"op": "list", "cursor": cursor}, &v)
	return
}
func (p *agoraProvider) Page(ctx context.Context, id, cursor string) (v protocol.ConversationPage, err error) {
	_, err = p.call(ctx, map[string]any{"op": "page", "id": id, "cursor": cursor}, &v)
	return
}
func (p *agoraProvider) Models(ctx context.Context) ([]protocol.Model, error) {
	var result modelsResponse
	_, err := p.call(ctx, map[string]any{"op": "models"}, &result)
	return result.Models, err
}
func (p *agoraProvider) confirm(ctx context.Context, command map[string]any) error {
	var result struct{ Accepted bool }
	if _, err := p.call(ctx, command, &result); err != nil {
		return err
	}
	if !result.Accepted {
		return sourceUnsupported()
	}
	return nil
}
func (p *agoraProvider) RemoveQueued(ctx context.Context, id, queueID string) error {
	return p.confirm(ctx, map[string]any{"op": "queue-remove", "id": id, "queueId": queueID})
}

func (p *agoraProvider) Stop(ctx context.Context, id, turn string) error {
	return p.confirm(ctx, map[string]any{"op": "stop", "id": id, "turnId": turn})
}
func (p *agoraProvider) DesktopControl(ctx context.Context, id, action string, input map[string]any) error {
	if action != "compact" || len(input) > 0 {
		return sourceUnsupported()
	}
	return p.confirm(ctx, map[string]any{"op": "compact", "id": id})
}
func agoraSettings(cmd map[string]any, s protocol.SessionSettings) map[string]any {
	for key, value := range createSettingsObject(s) {
		cmd[key] = value
	}
	return cmd
}

func (p *agoraProvider) ComposerTools(ctx context.Context, id, model string) (result protocol.ComposerTools, err error) {
	_, err = p.call(ctx, map[string]any{"op": "composer-tools", "id": id, "model": model}, &result)
	return result, err
}

func (p *agoraProvider) UpdateSettings(ctx context.Context, id string, s protocol.SessionSettings) error {
	return p.confirm(ctx, agoraSettings(map[string]any{"op": "settings", "id": id}, s))
}
func (p *agoraProvider) Rename(ctx context.Context, id, title string) (v protocol.Session, err error) {
	_, err = p.call(ctx, map[string]any{"op": "rename", "id": id, "title": title}, &v)
	if err == nil && v.ID != id {
		err = sourceAccessChanged()
	}
	return
}
func (p *agoraProvider) Send(ctx context.Context, id, text, client string) (v protocol.SendReceipt, err error) {
	return p.SendWithAttachments(ctx, id, text, nil, client)
}

func (p *agoraProvider) SendWithAttachments(ctx context.Context, id, text string, ids []string, client string) (v protocol.SendReceipt, err error) {
	cmd := map[string]any{"op": "send", "id": id, "text": text, "clientId": client}
	if len(ids) > 0 {
		// Distinct operations fail closed on older Desktop builds. A text-only
		// dispatch must never be acknowledged for a request with files.
		cmd["op"], cmd["uploadIds"] = "send-files", ids
	}
	_, err = p.call(ctx, cmd, &v)
	if err == nil && !validInputReceipt(v, client, true) {
		err = errors.New("Invalid Agora Desktop receipt")
	}
	return
}
func (p *agoraProvider) Create(ctx context.Context, text, client string, s protocol.SessionSettings) (protocol.Session, protocol.SendReceipt, error) {
	return p.CreateWithAttachments(ctx, text, nil, client, s)
}

func (p *agoraProvider) CreateWithAttachments(ctx context.Context, text string, ids []string, client string, s protocol.SessionSettings) (protocol.Session, protocol.SendReceipt, error) {
	var result struct {
		Session protocol.Session
		protocol.SendReceipt
	}
	cmd := map[string]any{"op": "create", "text": text, "clientId": client}
	if len(ids) > 0 {
		cmd["op"], cmd["uploadIds"] = "create-files", ids
	}
	_, err := p.call(ctx, agoraSettings(cmd, s), &result)
	if err == nil && (!validSessionRef(result.Session.ID) || result.TurnID == "" || result.ClientID != client) {
		err = errors.New("Invalid Agora Desktop receipt")
	}
	return result.Session, result.SendReceipt, err
}

func (p *agoraProvider) MessageAction(ctx context.Context, id string, action messageAction) (result actionReceipt, err error) {
	cmd := action.payload()
	cmd["op"], cmd["id"] = "message-action", id
	_, err = p.call(ctx, cmd, &result)
	return
}

func (p *agoraProvider) Answer(ctx context.Context, id string, input map[string]any) error {
	page, err := p.Page(ctx, id, "")
	if err != nil {
		return err
	}
	if page.Runtime == nil {
		return activeTurnChanged()
	}
	q := page.Runtime.Question
	answers, err := parseNativeAnswers(input, q)
	if err != nil {
		return err
	}
	if q.Approval != "" {
		choice := answers["decision"]
		if q.Async || len(choice) != 1 || (choice[0] != "allow-once" && choice[0] != "deny") {
			return sourceUnsupported()
		}
	}
	return p.confirm(ctx, map[string]any{"op": "answer", "id": id, "requestId": q.ID, "turnId": q.TurnID, "answers": answers})
}

func (p *agoraProvider) ReadAttachment(ctx context.Context, id, messageID, ref string, write nativeStream) error {
	_, err := p.call(ctx, map[string]any{"op": "attachment", "id": id, "messageId": messageID, "reference": ref}, write)
	return err
}
