package service

import (
	"context"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/newo-ether/filo/internal/protocol"
)

// terminalService implements the same session API as the Desktop service.
// Only a live TUI route can originate an ID. Neither a service record nor
// persisted history grants CLI access.
type terminalHosts interface {
	hosts(context.Context) ([]nativeHost, string, error)
}

type terminalService struct{ terminalHosts }

func (p *terminalService) discover(ctx context.Context, _ func(context.Context) error) (string, error) {
	hosts, scope, err := p.hosts(ctx)
	if err != nil {
		return "", err
	}
	if len(terminalOwners(hosts)) == 0 {
		for _, h := range hosts {
			if validSessionRef(h.sessionID) { // Conflicting claims are not an idle terminal.
				return "", sourceUnsupported()
			}
		}
		return "", protocol.ErrSessionGone
	}
	return scope, nil
}

func terminalOwners(hosts []nativeHost) map[string]nativeHost {
	owners := make(map[string]nativeHost)
	for _, h := range hosts {
		if !validSessionRef(h.sessionID) {
			continue
		}
		if _, duplicate := owners[h.sessionID]; duplicate {
			owners[h.sessionID] = nativeHost{}
		} else {
			owners[h.sessionID] = h
		}
	}
	for id, h := range owners {
		if h.pipe == "" {
			delete(owners, id)
		}
	}
	return owners
}

type terminalCommand struct {
	SessionID string `json:"sessionID"`
	Operation string `json:"operation"`
	Cursor    string `json:"cursor,omitempty"`
	Item      string `json:"item,omitempty"`
	Input     any    `json:"input,omitempty"`
}

func (p *terminalService) request(ctx context.Context, path string, input, out any) error {
	method := http.MethodGet
	if input != nil {
		method = http.MethodPost
	}
	return p.do(ctx, method, path, input, out)
}
func (p *terminalService) do(ctx context.Context, method, path string, input, out any) error {
	hosts, _, err := p.hosts(ctx)
	if err != nil {
		return err
	}
	owners := terminalOwners(hosts)
	if len(owners) == 0 {
		return sourceAccessChanged()
	}
	path, query, _ := strings.Cut(path, "?")
	if method == http.MethodGet && path == "session" {
		data, ok := out.(*openCodePage[openCodeSession])
		if !ok || urlValues(query).Get("cursor") != "" {
			return sourceUnsupported()
		}
		data.Data = []openCodeSession{}
		data.Cursor = &struct{ Next *string }{}
		for id, host := range owners {
			var item struct{ Data openCodeSession }
			if err := host.call(ctx, "session", terminalCommand{SessionID: id, Operation: "get"}, &item); err != nil {
				return err
			}
			if item.Data.ID != id {
				return sourceAccessChanged()
			}
			data.Data = append(data.Data, item.Data)
		}
		sort.Slice(data.Data, func(i, j int) bool {
			a, b := data.Data[i], data.Data[j]
			if a.Time.Updated == b.Time.Updated {
				return a.ID < b.ID
			}
			return a.Time.Updated > b.Time.Updated
		})
		return nil
	}
	if path == "model" && method == http.MethodGet {
		// The public model endpoint is source-scoped, never combine accounts.
		for _, h := range hosts {
			if _, ok := owners[h.sessionID]; ok {
				return h.call(ctx, "session", terminalCommand{SessionID: h.sessionID, Operation: "model"}, out)
			}
		}
		return sourceAccessChanged()
	}
	command, err := terminalAction(method, path, query, input)
	if err != nil {
		return err
	}
	host, ok := owners[command.SessionID]
	if !ok {
		return protocol.ErrSessionGone
	}
	return host.call(ctx, "session", command, out)
}

func terminalAction(method, path, query string, input any) (terminalCommand, error) {
	var req terminalCommand
	parts := strings.Split(path, "/")
	if len(parts) < 2 || parts[0] != "session" {
		return req, sourceUnsupported()
	}
	id, err := url.PathUnescape(parts[1])
	if err != nil || !validSessionRef(id) {
		return req, sourceUnsupported()
	}
	req.SessionID, req.Input = id, input
	suffix := strings.Join(parts[2:], "/")
	switch method + " " + suffix {
	case "GET ":
		req.Operation = "get"
	case "GET message":
		req.Operation = "message"
		req.Cursor = urlValues(query).Get("cursor")
		if req.Cursor == "" && urlValues(query).Get("limit") == "1" {
			req.Input = map[string]int{"limit": 1}
		}
	case "GET model":
		req.Operation = "model"
	case "GET inbox", "GET form", "GET permission":
		req.Operation = suffix
	case "PATCH ":
		patch, ok := input.(map[string]any)
		if !ok || len(patch) != 1 || patch["title"] == nil {
			return req, sourceUnsupported()
		}
		req.Operation = "rename"
	case "POST model":
		req.Operation = "select"
	case "POST prompt":
		req.Operation = "send"
	case "POST compact":
		req.Operation = "compact"
	case "POST interrupt":
		req.Operation = "stop"
	default:
		if method != http.MethodPost || len(parts) != 5 || parts[4] != "reply" {
			return req, sourceUnsupported()
		}
		item, err := url.PathUnescape(parts[3])
		if err != nil || !validSessionRef(item) {
			return req, sourceUnsupported()
		}
		req.Item = item
		switch parts[2] {
		case "permission":
			req.Operation = "decide"
		case "form":
			req.Operation = "answer"
		default:
			return req, sourceUnsupported()
		}
	}
	return req, nil
}

func urlValues(query string) url.Values {
	values, _ := url.ParseQuery(query)
	return values
}
