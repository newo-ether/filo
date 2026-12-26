package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

// This is the official OpenCode background service discovery record. It
// identifies a running local server. No API keys or provider accounts are read.
type codeService struct {
	path   string
	client *http.Client
}
type codeEndpoint struct {
	ID, URL, Password string
	PID               uint32
}

func newCodeService() *codeService {
	dir := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(dir) {
		home, err := os.UserHomeDir()
		if err == nil {
			dir = filepath.Join(home, ".local", "state")
		}
	}
	return &codeService{filepath.Join(dir, "opencode", "service.json"), localApplicationClient("opencode.exe", "opencode-cli.exe")}
}

func (p *codeService) endpoint() (codeEndpoint, string, error) {
	var ep codeEndpoint
	if !filepath.IsAbs(p.path) || !nativeAppRunning("opencode-desktop.exe") {
		return ep, "", sourceUnsupported()
	}
	f, err := os.Open(p.path)
	if err != nil {
		return ep, "", sourceUnsupported()
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 16385))
	if err != nil || len(data) > 16384 || json.Unmarshal(data, &ep) != nil || ep.Password == "" || ep.PID == 0 || ep.ID == "" {
		return codeEndpoint{}, "", sourceUnsupported()
	}
	target, err := url.Parse(ep.URL)
	if err != nil || target.Scheme != "http" || target.Hostname() != "127.0.0.1" || target.User != nil ||
		strings.TrimSuffix(ep.URL, "/") != "http://"+target.Host {
		return codeEndpoint{}, "", sourceUnsupported()
	}
	port, err := strconv.ParseUint(target.Port(), 10, 16)
	if err != nil || port == 0 {
		return codeEndpoint{}, "", sourceUnsupported()
	}
	ep.URL = "http://" + target.Host
	return ep, providerIdentity("opencode-desktop", p.path, ep.ID, ep.URL, strconv.FormatUint(uint64(ep.PID), 10), ep.Password), nil
}

func (p *codeService) discover(ctx context.Context, _ func(context.Context) error) (string, error) {
	ep, scope, err := p.endpoint()
	if err != nil {
		return "", err
	}
	bounded, cancel := context.WithTimeout(protocol.WithNativeScopeID(ctx, scope), 900*time.Millisecond)
	defer cancel()
	var info struct{ PID uint32 }
	if p.request(bounded, "info", nil, &info) != nil || info.PID != ep.PID {
		return "", sourceUnsupported()
	}
	return scope, nil
}

func (p *codeService) request(ctx context.Context, path string, input, out any) error {
	method := http.MethodGet
	if input != nil {
		method = http.MethodPost
	}
	return p.do(ctx, method, path, input, out)
}

func (p *codeService) do(ctx context.Context, method, path string, input, out any) error {
	ep, scope, err := p.endpoint()
	if err != nil {
		return err
	}
	if expected := protocol.NativeScopeID(ctx); expected != "" && expected != scope {
		return sourceAccessChanged()
	}
	var body io.Reader
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	ctx = (nativePeer{ep.URL, ep.PID}).context(ctx)
	req, err := http.NewRequestWithContext(ctx, method, ep.URL+"/api/"+path, body)
	if err != nil {
		return sourceUnsupported()
	}
	req.SetBasicAuth("opencode", ep.Password)
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return errors.New("OpenCode local service is unavailable")
	}
	return readSessionReply(resp, out)
}
