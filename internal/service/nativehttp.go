package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

// A private, per-profile endpoint is selected by the ordinary Windows user.
// It cannot be overridden by a public request, environment proxy or redirect.
type localEndpoint struct {
	Port          int    `json:"port"`
	Profile       string `json:"profile"`
	TLS           bool   `json:"tls"`
	Authorization string `json:"authorization,omitempty"`
	Cookie        string `json:"cookie,omitempty"`
}

type sessionAPI interface {
	discover(context.Context, func(context.Context) error) (string, error)
	request(context.Context, string, any, any) error
}

type localReader struct {
	source, path string
	client       *http.Client
	mu           sync.Mutex
	checked      string
	expires      time.Time
	available    bool
}

// Cache reachability only. Every read still verifies the current file and
// credentials, and a changed profile cannot reuse this result.
func (p *localReader) discover(ctx context.Context, probe func(context.Context) error) (string, error) {
	_, scope, err := p.endpoint()
	if err != nil {
		return "", err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.checked != scope || time.Now().After(p.expires) {
		bounded, cancel := context.WithTimeout(protocol.WithNativeScopeID(ctx, scope), 900*time.Millisecond)
		defer cancel()
		err = probe(bounded)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		p.checked = scope
		p.available = err == nil
		p.expires = time.Now().Add(5 * time.Second)
	}
	if !p.available {
		return "", sourceUnsupported()
	}
	return scope, nil
}

func newLocalReader(source string) *localReader {
	return &localReader{source: source, path: filepath.Join(os.Getenv("LOCALAPPDATA"), "Filo", "providers", source+".json"),
		client: &http.Client{Transport: &http.Transport{MaxConnsPerHost: 6, MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second},
			Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (p *localReader) configured() bool {
	_, err := os.Lstat(p.path)
	return err == nil || !os.IsNotExist(err)
}
func (p *localReader) endpoint() (localEndpoint, string, error) {
	var cfg localEndpoint
	if !filepath.IsAbs(p.path) {
		return cfg, "", sourceUnsupported()
	}
	f, err := os.Open(p.path)
	if err != nil {
		return cfg, "", sourceUnsupported()
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 16385))
	if err != nil || len(raw) > 16384 || json.Unmarshal(raw, &cfg) != nil || cfg.Port < 1 || cfg.Port > 65535 ||
		!opaquePattern.MatchString(cfg.Profile) || !cfg.TLS && (cfg.Authorization != "" || cfg.Cookie != "") {
		return localEndpoint{}, "", sourceUnsupported()
	}
	return cfg, providerIdentity(p.source, string(raw)), nil
}
func (p *localReader) request(ctx context.Context, path string, input, out any) error {
	cfg, scope, err := p.endpoint()
	if err != nil {
		return err
	}
	if expected := protocol.NativeScopeID(ctx); expected != "" && scope != expected {
		return sourceAccessChanged()
	}
	method := http.MethodGet
	var body io.Reader
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			return err
		}
		method = http.MethodPost
		body = bytes.NewReader(raw)
	}
	scheme := "http"
	if cfg.TLS {
		scheme = "https"
	}
	req, err := http.NewRequestWithContext(ctx, method, scheme+"://127.0.0.1:"+strconv.Itoa(cfg.Port)+"/api/"+path, body)
	if err != nil {
		return sourceUnsupported()
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cfg.Authorization != "" {
		req.Header.Set("Authorization", cfg.Authorization)
	}
	if cfg.Cookie != "" {
		req.Header.Set("Cookie", cfg.Cookie)
	}
	response, err := p.client.Do(req)
	if err != nil {
		return errors.New("Local session API unavailable")
	}
	return readSessionReply(response, out)
}
func readSessionReply(response *http.Response, out any) error {
	defer response.Body.Close()
	if response.StatusCode == http.StatusNoContent && out == nil {
		return nil
	}
	if response.StatusCode != 200 {
		return errors.New("Local session API refused the operation")
	}
	const maxBody = 8 << 20
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	if err != nil || len(raw) > maxBody || json.Unmarshal(raw, out) != nil {
		return errors.New("Invalid local session response")
	}
	return nil
}

func snapshotCapabilities() protocol.AdapterCapabilities {
	return protocol.AdapterCapabilities{History: true, HistoryMode: "bounded", Live: true, LazyMessages: true,
		ActiveSend: "unsupported", Settings: []string{}, Controls: &protocol.SessionControls{}}
}

type textPart struct {
	Type string
	Text string
}

func textContent(parts []textPart) string {
	var text bytes.Buffer
	for _, part := range parts {
		if part.Type == "text" {
			text.WriteString(part.Text)
		}
	}
	return text.String()
}
func appendNativeText(page *protocol.ConversationPage, id, role, text string, at protocol.Number) {
	turn := id
	if role == "assistant" && len(page.Messages) > 0 {
		turn = page.Messages[len(page.Messages)-1].TurnID
	}
	page.Messages = append(page.Messages, protocol.Message{MessageIdentity: protocol.MessageIdentity{ID: id, NativeID: id,
		TurnID: turn, Role: role, Timestamp: at}, Text: protocol.Text(text)})
}
