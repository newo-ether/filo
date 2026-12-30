//go:build windows

package service

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/codex"
)

func TestCLIRelayResolvesActualConnectedWindowsPeer(t *testing.T) {
	// Use only synthetic WebSockets. The client PID must be derived from
	// the established inbound flow, never a request header or a port alone.
	req, ack := relayStart(121, resumedCLI)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := codex.UpgradeWebSocket(w, r)
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.Terminate()
		got, err := ws.ReadMessage()
		if err != nil || !bytes.Equal(got, req) {
			t.Error("unexpected relay payload", err)
			return
		}
		if err = ws.WriteText(ack); err != nil {
			t.Error(err)
			return
		}
		_, _ = ws.ReadMessage()
	}))
	defer backend.Close()
	p := &codexWSPump{token: strings.Repeat("x", 64), dial: func(ctx context.Context, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", strings.TrimPrefix(backend.URL, "http://"))
	}}
	server := httptest.NewServer(p.handler())
	defer server.Close()
	before := time.Now()
	c, err := codex.DialWebSocket(t.Context(), strings.Replace(server.URL, "http:", "ws:", 1), http.Header{"Authorization": {"Bearer " + p.token}}, time.Second*4)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Terminate()
	if err := c.WriteText(req); err != nil {
		t.Fatal(err)
	}
	got, err := c.ReadMessage()
	if err != nil || !bytes.Equal(got, ack) {
		t.Fatal("relay altered the response", err)
	}
	read := p.selections.observe(func(context.Context) ([]cliTUIProcess, error) {
		return []cliTUIProcess{{PID: os.Getpid(), Created: before, Remote: true}, {PID: os.Getpid() + 1, Created: before, Remote: true}}, nil
	})
	rows, err := read(t.Context())
	if err != nil || len(rows) != 1 || rows[0].PID != os.Getpid() || rows[0].selection.id != resumedCLI {
		t.Fatal("unverified inbound peer", rows, err)
	}
}
