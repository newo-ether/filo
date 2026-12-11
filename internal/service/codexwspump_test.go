package service

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/codex"
)

func TestCodexWSPumpTokenPattern(t *testing.T) {
	if !codexWSPumpTokenPattern(strings.Repeat("a1", 32)) {
		t.Fatal("A 64 character hex token must be admitted")
	}
	for _, token := range []string{"", strings.Repeat("a", 63), strings.Repeat("a", 65),
		strings.Repeat("A", 64), strings.Repeat("g", 64), strings.Repeat(" a", 32)} {
		if codexWSPumpTokenPattern(token) {
			t.Fatalf("Token %q must be refused", token)
		}
	}
}

func TestStartCodexWSPumpPublishesEndpoint(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	socket := filepath.Join(shortSocketDir(t), "daemon.sock")
	pump, err := startCodexWSPump(socket)
	if err != nil {
		t.Fatal(err)
	}
	defer pump.Close()
	endpoint, err := ReadCodexWSEndpoint()
	if err != nil {
		t.Fatal(err)
	}
	if endpoint.Version != 1 || endpoint.PID != os.Getpid() || endpoint.Token != pump.token || endpoint.Socket != socket {
		t.Fatalf("Endpoint record does not describe this pump: %+v", endpoint)
	}
	if endpoint.Port != pump.listener.Addr().(*net.TCPAddr).Port {
		t.Fatal("Endpoint port does not match the listener")
	}
	if _, err := os.Stat(mustCodexWSEndpointPath(t)); err != nil {
		t.Fatal(err)
	}
	pump.Close()
	if _, err := os.Stat(mustCodexWSEndpointPath(t)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Close must withdraw the endpoint record, got %v", err)
	}
}

func TestStartCodexWSPumpRefusesInvalidSocket(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	for _, socket := range []string{"relative.sock", filepath.Join(os.TempDir(), strings.Repeat("x", 120))} {
		if _, err := startCodexWSPump(socket); err == nil {
			t.Fatalf("Socket %q must be refused", socket)
		}
	}
}

func TestReadCodexWSEndpointRefusesCorruption(t *testing.T) {
	directory := t.TempDir()
	t.Setenv("LOCALAPPDATA", directory)
	path := mustCodexWSEndpointPath(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"", "{", `{"version":2,"port":1,"token":"` + strings.Repeat("a", 64) + `"}`,
		`{"version":1,"port":0,"token":"` + strings.Repeat("a", 64) + `"}`,
		`{"version":1,"port":70000,"token":"` + strings.Repeat("a", 64) + `"}`,
		`{"version":1,"port":1234,"token":"short"}`} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadCodexWSEndpoint(); err == nil {
			t.Fatalf("Endpoint body %q must be refused", body)
		}
	}
}

func TestCodexWSPumpAuthentication(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	pump, err := startCodexWSPump(filepath.Join(shortSocketDir(t), "missing.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer pump.Close()
	handler := pump.handler()
	for _, header := range []string{"", "Bearer ", "Bearer wrong", "Basic " + pump.token} {
		request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/", nil)
		if header != "" {
			request.Header.Set("Authorization", header)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("Header %q must be refused with 401, got %d", header, recorder.Code)
		}
	}
	request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/", nil)
	request.Header.Set("Authorization", "Bearer "+pump.token)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	// The socket does not exist, so an authenticated request stays an error.
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("A missing daemon must report 503, got %d", recorder.Code)
	}
}

func TestCodexWSPumpRelaysBothDirections(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	daemon := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		socket, err := codex.UpgradeWebSocket(writer, request)
		if err != nil {
			return
		}
		defer socket.Terminate()
		message, err := socket.ReadMessage()
		if err != nil {
			return
		}
		if err := socket.WriteText(message); err != nil {
			return
		}
		_ = socket.WriteText([]byte("bye"))
	}))
	defer daemon.Close()
	pump, err := startCodexWSPump(filepath.Join(shortSocketDir(t), "daemon.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer pump.Close()
	pump.dial = func(ctx context.Context, _ string) (net.Conn, error) {
		dialer := &net.Dialer{Timeout: 2 * time.Second}
		return dialer.DialContext(ctx, "tcp", strings.TrimPrefix(daemon.URL, "http://"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := net.DialTimeout("tcp", pump.listener.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+pump.token)
	client, err := codex.DialWebSocketOver(ctx, conn, "ws://127.0.0.1:"+portOf(t, pump)+"/", headers)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.WriteText([]byte("question")); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"question", "bye"} {
		message, err := client.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		if string(message) != want {
			t.Fatalf("Got %q, want %q", message, want)
		}
	}
	if _, err := client.ReadMessage(); !errors.Is(err, codex.ErrWebSocketClosed) {
		t.Fatalf("Daemon termination must end the relay, got %v", err)
	}
}

func TestCodexWSPumpClientGoneEndsRelay(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	reached := make(chan struct{}, 1)
	released := make(chan struct{}, 1)
	daemon := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		socket, err := codex.UpgradeWebSocket(writer, request)
		if err != nil {
			return
		}
		defer socket.Terminate()
		reached <- struct{}{}
		// The daemon now waits; only the pump can release this connection.
		_, _ = socket.ReadMessage()
		released <- struct{}{}
	}))
	defer daemon.Close()
	pump, err := startCodexWSPump(filepath.Join(shortSocketDir(t), "daemon.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer pump.Close()
	pump.dial = func(ctx context.Context, _ string) (net.Conn, error) {
		dialer := &net.Dialer{Timeout: 2 * time.Second}
		return dialer.DialContext(ctx, "tcp", strings.TrimPrefix(daemon.URL, "http://"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := net.DialTimeout("tcp", pump.listener.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+pump.token)
	if _, err := codex.DialWebSocketOver(ctx, conn, "ws://127.0.0.1:"+portOf(t, pump)+"/", headers); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Fatal("The pump never reached the daemon")
	}
	// The client transport vanishes without a close handshake; the pump must
	// notice and release the daemon leg it opened for this relay.
	_ = conn.Close()
	select {
	case <-released:
	case <-time.After(5 * time.Second):
		t.Fatal("The pump must release the daemon leg after the client leaves")
	}
}

func TestStandalonePumpSocketPrefersConfiguration(t *testing.T) {
	directory, err := os.MkdirTemp("", "ps")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(directory)
	socket := filepath.Join(directory, "control.sock")
	config := map[string]any{"codexDaemonSocket": socket}
	got, err := standalonePumpSocket(config, "S-1-5-21-1")
	if err != nil {
		t.Fatal(err)
	}
	if got != socket {
		t.Fatalf("Got %q, want the configured socket", got)
	}
	if _, err := standalonePumpSocket(map[string]any{"codexDaemonSocket": "relative"}, ""); err == nil {
		t.Fatal("A relative configured socket must be refused")
	}
	if _, err := standalonePumpSocket(map[string]any{"codexDaemonSocket": strings.Repeat("x", 120)}, ""); err == nil {
		t.Fatal("An overlong configured socket must be refused")
	}
}

func mustCodexWSEndpointPath(t *testing.T) string {
	t.Helper()
	path, err := CodexWSEndpointPath()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// shortSocketDir keeps daemon socket paths well inside the 108 byte AF_UNIX
// limit regardless of how long the temp root and test name grow.
func shortSocketDir(t *testing.T) string {
	t.Helper()
	directory, err := os.MkdirTemp("", "ps")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(directory) })
	return directory
}

func portOf(t *testing.T, pump *codexWSPump) string {
	t.Helper()
	return strconv.Itoa(pump.listener.Addr().(*net.TCPAddr).Port)
}
