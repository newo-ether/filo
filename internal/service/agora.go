package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

func agoraCapabilities() protocol.AdapterCapabilities {
	return protocol.AdapterCapabilities{History: true, HistoryMode: "complete", Live: true, LazyMessages: true,
		Create: true, IdleSend: true, ActiveSend: "unsupported", Stop: true, Rename: true, Models: true, Settings: []string{"model"},
		Controls: &protocol.SessionControls{Compact: true}}
}

type agoraProvider struct {
	keyPath string
	dial    func(context.Context, string) (net.Conn, error)
}

func openAgora(_ string) snapshotProvider {
	return &agoraProvider{filepath.Join(os.Getenv("LOCALAPPDATA"), "AgoraDesktop", "filo-remote.key"), dialAgora}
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
	if !filepath.IsAbs(p.keyPath) {
		return "", sourceUnsupported()
	}
	f, err := os.Open(p.keyPath)
	if err != nil {
		return "", sourceUnsupported()
	}
	key, err := io.ReadAll(io.LimitReader(f, 33))
	f.Close()
	if err != nil || len(key) != 32 {
		return "", sourceUnsupported()
	}
	hash := sha256.Sum256(key)
	scope := providerIdentity("agora-desktop", hex.EncodeToString(hash[:]))
	if expected := protocol.NativeScopeID(ctx); expected != "" && expected != scope {
		return "", sourceAccessChanged()
	}
	dialCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	conn, err := p.dial(dialCtx, "agora-filo-"+hex.EncodeToString(hash[:]))
	if err != nil {
		return "", errors.New("Agora Desktop remote is unavailable")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err := exchangeAgora(conn, key, command, out); err != nil {
		return "", err
	}
	return scope, nil
}

func exchangeAgora(c net.Conn, key []byte, command map[string]any, out any) error {
	if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	nonce := make([]byte, 32)
	if _, err := io.ReadFull(c, nonce); err != nil {
		return err
	}
	proof := func(role byte) []byte {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte{role})
		mac.Write(nonce)
		return mac.Sum(nil)
	}
	if _, err := c.Write(proof(1)); err != nil {
		return err
	}
	response := make([]byte, 32)
	if _, err := io.ReadFull(c, response); err != nil || !hmac.Equal(response, proof(2)) {
		return sourceAccessChanged()
	}
	data, err := json.Marshal(command)
	if err != nil || len(data) > 1<<20 {
		return sourceUnsupported()
	}
	if err = c.SetDeadline(time.Now().Add(90 * time.Second)); err != nil {
		return err
	}
	if err = binary.Write(c, binary.LittleEndian, uint32(len(data))); err != nil {
		return err
	}
	if _, err = c.Write(data); err != nil {
		return err
	}
	var length uint32
	if err = binary.Read(c, binary.LittleEndian, &length); err != nil {
		return err
	}
	if length == 0 || length > 8<<20 {
		return errors.New("Invalid Desktop reply length")
	}
	body := make([]byte, length)
	if _, err = io.ReadFull(c, body); err != nil {
		return err
	}
	var status struct{ Refused bool }
	if json.Unmarshal(body, &status) != nil || status.Refused {
		return errors.New("Agora Desktop refused this operation")
	}
	return json.Unmarshal(body, out)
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
func (p *agoraProvider) Stop(ctx context.Context, id, turn string) error {
	return p.confirm(ctx, map[string]any{"op": "stop", "id": id, "turnId": turn})
}
func (p *agoraProvider) DesktopControl(ctx context.Context, id, action string, input map[string]any) error {
	if action != "compact" || len(input) > 0 {
		return sourceUnsupported()
	}
	return p.confirm(ctx, map[string]any{"op": "compact", "id": id})
}
func (p *agoraProvider) UpdateSettings(ctx context.Context, id string, s protocol.SessionSettings) error {
	if !s.Model.Known || s.Effort.Known || s.ServiceTier.Known {
		return sourceUnsupported()
	}
	return p.confirm(ctx, map[string]any{"op": "settings", "id": id, "model": s.Model.Value})
}
func (p *agoraProvider) Rename(ctx context.Context, id, title string) (v protocol.Session, err error) {
	_, err = p.call(ctx, map[string]any{"op": "rename", "id": id, "title": title}, &v)
	if err == nil && v.ID != id {
		err = sourceAccessChanged()
	}
	return
}
func (p *agoraProvider) Send(ctx context.Context, id, text, client string) (v protocol.SendReceipt, err error) {
	_, err = p.call(ctx, map[string]any{"op": "send", "id": id, "text": text, "clientId": client}, &v)
	return
}
func (p *agoraProvider) Create(ctx context.Context, text, client string, s protocol.SessionSettings) (protocol.Session, protocol.SendReceipt, error) {
	var result struct {
		Session protocol.Session
		protocol.SendReceipt
	}
	cmd := map[string]any{"op": "create", "text": text, "clientId": client}
	if s.Model.Known {
		cmd["model"] = s.Model.Value
	}
	_, err := p.call(ctx, cmd, &result)
	if err == nil && (!validSessionRef(result.Session.ID) || result.TurnID == "" || result.ClientID != client) {
		err = errors.New("Invalid Agora Desktop receipt")
	}
	return result.Session, result.SendReceipt, err
}
