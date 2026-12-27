package service

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/codex"
	"github.com/newo-ether/filo/internal/codexshim"
)

// fakeShimServer is the wire of one shim rendezvous: the authenticated
// initialize handshake and echo answers for everything else. Every accepted
// connection is tracked so a test can end it server side, exactly like the
// real shim dies when its native child exits.
type fakeShimServer struct {
	server *http.Server

	mu          sync.Mutex
	sockets     []*codex.WebSocket
	connections atomic.Int64
}

func startFakeShimServer(t *testing.T) (codexshim.RuntimeRecord, *fakeShimServer) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("bind the fake shim endpoint: %v", err)
	}
	token := strings.Repeat("a1", 32)
	fake := &fakeShimServer{}
	fake.server = &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer "+token {
			writer.WriteHeader(http.StatusUnauthorized)
			return
		}
		socket, upgradeErr := codex.UpgradeWebSocket(writer, request)
		if upgradeErr != nil {
			return
		}
		fake.mu.Lock()
		fake.sockets = append(fake.sockets, socket)
		fake.mu.Unlock()
		fake.connections.Add(1)
		go serveFakeShimSocket(socket)
	})}
	go func() { _ = fake.server.Serve(listener) }()
	record := codexshim.RuntimeRecord{
		Port:      listener.Addr().(*net.TCPAddr).Port,
		Token:     token,
		PID:       os.Getpid(),
		CodexPath: filepath.Join(t.TempDir(), "codex"),
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}
	t.Cleanup(fake.stop)
	return record, fake
}

func serveFakeShimSocket(socket *codex.WebSocket) {
	defer socket.Terminate()
	for {
		message, err := socket.ReadMessage()
		if err != nil {
			return
		}
		var packet struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(message, &packet) != nil {
			continue
		}
		// Notifications carry no id and must never receive a packet: the
		// joined Rpc treats an unasked-for line as a protocol violation.
		if len(packet.ID) == 0 {
			continue
		}
		var payload []byte
		if packet.Method == "initialize" {
			payload, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": packet.ID,
				"result": map[string]any{"codexHome": "fake-home"}})
		} else {
			payload, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": packet.ID,
				"result": map[string]any{}})
		}
		if socket.WriteText(payload) != nil {
			return
		}
	}
}

// dropSockets ends every accepted connection, the server-side analogue of the
// shim dying underneath the keeper.
func (f *fakeShimServer) dropSockets() {
	f.mu.Lock()
	sockets := append([]*codex.WebSocket(nil), f.sockets...)
	f.mu.Unlock()
	for _, socket := range sockets {
		socket.Terminate()
	}
}

func (f *fakeShimServer) stop() {
	_ = f.server.Close()
	f.dropSockets()
}

func (f *fakeShimServer) connectionCount() int64 {
	return f.connections.Load()
}

// TestRunTaskExecutorFallsThroughWhenTheShimIsAbsent pins the ordinary path:
// with no published rendezvous the run reaches the desktop runtime resolver
// exactly as it always did, and the shim's claim never blocks admission.
func TestRunTaskExecutorFallsThroughWhenTheShimIsAbsent(t *testing.T) {
	f := newExecutorProcessFixture(t)
	f.writeConfig(nil)
	options := f.options(time.Hour)
	resolved := false
	options.DesktopRuntime = func() (string, error) {
		resolved = true
		return "", errors.New("runtime resolver reached")
	}
	options.ShimConnect = func(context.Context, time.Duration) (*codexshim.Rendezvous, error) {
		return nil, codexshim.ErrNoRuntimeFile
	}
	err := RunTaskExecutorWith(options)
	if err == nil || !strings.Contains(err.Error(), "runtime resolver reached") {
		t.Fatalf("fall-through run = %v", err)
	}
	if !resolved {
		t.Fatal("the ordinary lifecycle never reached the desktop runtime")
	}
}

// TestRunTaskExecutorServesThePublishedShimEndpoint runs the shim-backed
// lifecycle against a fake rendezvous: the keeper joins the published
// endpoint, serves clients on its private URL, re-discovers after a transport
// loss, and ends on its own once the shim retires its record.
func TestRunTaskExecutorServesThePublishedShimEndpoint(t *testing.T) {
	f := newExecutorProcessFixture(t)
	f.writeConfig(nil)
	record, fake := startFakeShimServer(t)
	runtimePath := filepath.Join(t.TempDir(), codexshim.RuntimeFileName)
	if err := codexshim.WriteRuntime(runtimePath, record); err != nil {
		t.Fatalf("publish the fake rendezvous: %v", err)
	}
	options := f.options(time.Hour)
	options.ReconnectDelay = 400 * time.Millisecond
	options.ShimConnect = func(ctx context.Context, timeout time.Duration) (*codexshim.Rendezvous, error) {
		return codexshim.Join(ctx, runtimePath, timeout)
	}
	options.DesktopRuntime = func() (string, error) {
		t.Error("the shim path consulted the desktop runtime resolver")
		return "", nil
	}
	done := make(chan error, 1)
	go func() { done <- RunTaskExecutorWith(options) }()
	waitForCondition(t, 20*time.Second, "shim-backed readiness", func() bool {
		state, exists := readExecutorStateView(t, f.directory)
		return exists && state.Phase == "ready" && state.URL != nil
	})

	// A Filo-style client joins the published executor with the executor
	// credential, exactly like the factory does.
	state, _ := readExecutorStateView(t, f.directory)
	conn, err := codex.ConnectCodexHost(context.Background(), *state.URL,
		codex.HostOptions{Token: &f.config.Token, Timeout: 10 * time.Second})
	if err != nil {
		t.Fatalf("a client cannot join the published executor: %v", err)
	}
	conn.Close()

	// Transport loss while the record survives: the keeper re-discovers and
	// rejoins the same endpoint.
	fake.dropSockets()
	waitForCondition(t, 20*time.Second, "the shim rejoin", func() bool {
		return fake.connectionCount() >= 2
	})
	waitForCondition(t, 20*time.Second, "readiness after the rejoin", func() bool {
		view, exists := readExecutorStateView(t, f.directory)
		return exists && view.Phase == "ready" && view.URL != nil
	})

	// The shim retires: the server dies and the record disappears. The run
	// must end on its own, exactly like the default lifecycle's dead child.
	fake.stop()
	if err := codexshim.RemoveRuntime(runtimePath); err != nil {
		t.Fatalf("remove the rendezvous: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the shim-backed run ended with %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the run never ended after the shim retired its endpoint")
	}
	view, exists := readExecutorStateView(t, f.directory)
	if !exists || view.Phase != "exited" {
		t.Fatalf("the final phase = %+v", view)
	}
}

// TestRunTaskExecutorShimRetirementOnlyClosesTheConnection pins the retirement
// contract: releasing a shim-backed task closes the keeper's client connection
// and nothing else, because Desktop owns the shim's lifetime. The published
// rendezvous must survive retirement untouched.
func TestRunTaskExecutorShimRetirementOnlyClosesTheConnection(t *testing.T) {
	f := newExecutorProcessFixture(t)
	f.writeConfig(nil)
	record, fake := startFakeShimServer(t)
	runtimePath := filepath.Join(t.TempDir(), codexshim.RuntimeFileName)
	if err := codexshim.WriteRuntime(runtimePath, record); err != nil {
		t.Fatalf("publish the fake rendezvous: %v", err)
	}
	options := f.options(300 * time.Millisecond)
	options.ShimConnect = func(ctx context.Context, timeout time.Duration) (*codexshim.Rendezvous, error) {
		return codexshim.Join(ctx, runtimePath, timeout)
	}
	options.DesktopRuntime = func() (string, error) {
		t.Error("the shim path consulted the desktop runtime resolver")
		return "", nil
	}
	done := make(chan error, 1)
	go func() { done <- RunTaskExecutorWith(options) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the shim-backed run ended with %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("retirement never released the shim-backed executor")
	}
	view, exists := readExecutorStateView(t, f.directory)
	if !exists || view.Phase != "retired" {
		t.Fatalf("the final phase = %+v", view)
	}
	// Retirement closed this client connection; the shim's own rendezvous and
	// lifetime belong to Desktop and must remain exactly as they were.
	if _, err := codexshim.Discover(runtimePath); err != nil {
		t.Fatalf("retirement touched the published rendezvous: %v", err)
	}
	if fake.connectionCount() < 1 {
		t.Fatal("the keeper never joined the shim endpoint")
	}
}
