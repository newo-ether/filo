package service

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/newo-ether/filo/internal/codex"
)

// The Codex WebSocket pump lets an elevated Codex TUI attach to the running
// user daemon. The native TUI only discovers its daemon through the AF_UNIX
// control socket while the process is non-elevated, so the codex wrapper adds
// an explicit --remote endpoint, and this pump carries that WebSocket to the
// very same control socket the non-elevated TUI would have used. It is a pure
// relay: it never starts, restarts or replaces the daemon, and a missing
// socket stays a reported error.
const (
	// codexWSPumpDirectoryName is the per-user Filo directory publishing the
	// endpoint record. LOCALAPPDATA is user private by default, so the token
	// never leaves the selected account.
	codexWSPumpDirectoryName = "Filo"
	// codexWSPumpEndpointName is the endpoint record one pump publishes.
	codexWSPumpEndpointName = "codex-ws-pump.json"
	// codexWSPumpHandshakeBudget bounds dial plus handshake of one relay leg.
	codexWSPumpHandshakeBudget = 10 * time.Second
)

// CodexWSEndpoint is the private record one pump publishes for the codex
// wrapper: where to reach the pump and which token authenticates one relay.
type CodexWSEndpoint struct {
	Version int    `json:"version"`
	PID     int    `json:"pid"`
	Port    int    `json:"port"`
	Token   string `json:"token"`
	Socket  string `json:"socket"`
}

// CodexWSEndpointPath resolves the endpoint record under LOCALAPPDATA\Filo.
func CodexWSEndpointPath() (string, error) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		return "", errors.New("LOCALAPPDATA is unavailable")
	}
	return filepath.Join(base, codexWSPumpDirectoryName, codexWSPumpEndpointName), nil
}

// ReadCodexWSEndpoint reads and validates the published pump endpoint. A
// wrapper treats any failure as "no pump" and passes the invocation through.
func ReadCodexWSEndpoint() (CodexWSEndpoint, error) {
	path, err := CodexWSEndpointPath()
	if err != nil {
		return CodexWSEndpoint{}, err
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return CodexWSEndpoint{}, err
	}
	var endpoint CodexWSEndpoint
	if err := json.Unmarshal(body, &endpoint); err != nil {
		return CodexWSEndpoint{}, err
	}
	if endpoint.Version != 1 || endpoint.Port <= 0 || endpoint.Port > 65535 || !codexWSPumpTokenPattern(endpoint.Token) {
		return CodexWSEndpoint{}, errors.New("Invalid Codex pump endpoint")
	}
	return endpoint, nil
}

// codexWSPumpTokenPattern admits the 64 hex characters one pump token uses.
func codexWSPumpTokenPattern(token string) bool {
	if len(token) != 64 {
		return false
	}
	for index := 0; index < len(token); index++ {
		char := token[index]
		if !(char >= '0' && char <= '9' || char >= 'a' && char <= 'f') {
			return false
		}
	}
	return true
}

// codexWSPump is one running loopback relay. Every field is fixed before the
// listener accepts, and Close withdraws the published endpoint record.
type codexWSPump struct {
	selections cliRelaySelections
	listener   net.Listener
	server     *http.Server
	token      string
	path       string
	// dial opens the daemon leg; tests replace it with a scripted endpoint.
	dial func(context.Context, string) (net.Conn, error)
}

// startCodexWSPump publishes one pump relaying socketPath on a random loopback
// port and returns it before the first request can arrive.
func startCodexWSPump(socketPath string) (*codexWSPump, error) {
	if !filepath.IsAbs(socketPath) || strings.ContainsAny(socketPath, "\x00\r\n") || len([]byte(socketPath)) >= 108 {
		return nil, errors.New("Invalid Codex pump socket path")
	}
	token, err := codexWSPumpToken()
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	pump := &codexWSPump{listener: listener, token: token, dial: daemonWSPumpDial(socketPath)}
	pump.server = &http.Server{Handler: pump.handler(), ReadHeaderTimeout: entryHeaderTimeout, MaxHeaderBytes: 16 << 10}
	go func() { _ = pump.server.Serve(listener) }()
	if err := pump.publish(socketPath); err != nil {
		_ = pump.server.Close()
		return nil, err
	}
	return pump, nil
}

// daemonWSPumpDial dials the daemon's AF_UNIX control socket. The pump runs as
// the selected user, so the kernel peer check the daemon performs sees the
// same identity an ordinary TUI would have.
func daemonWSPumpDial(socketPath string) func(context.Context, string) (net.Conn, error) {
	return func(ctx context.Context, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
	}
}

// Close stops the pump and withdraws its endpoint record. Active relays die
// with the process; the endpoint file goes away first so no new injection can
// name a dead pump.
func (pump *codexWSPump) Close() {
	_ = pump.server.Close()
	_ = pump.listener.Close()
	if pump.path != "" {
		_ = os.Remove(pump.path)
	}
}

func codexWSPumpToken() (string, error) {
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(key[:]), nil
}

// publish writes the endpoint record atomically under LOCALAPPDATA\Filo.
func (pump *codexWSPump) publish(socketPath string) error {
	path, err := CodexWSEndpointPath()
	if err != nil {
		return err
	}
	endpoint := CodexWSEndpoint{Version: 1, PID: os.Getpid(),
		Port: pump.listener.Addr().(*net.TCPAddr).Port, Token: pump.token, Socket: socketPath}
	body, err := json.Marshal(endpoint)
	if err != nil {
		return err
	}
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, body, 0o600); err != nil {
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	pump.path = path
	return nil
}

// handler answers one pump request: authenticate, reach the daemon, upgrade,
// then relay. The daemon leg is established before the upgrade, so a missing
// daemon stays a plain HTTP error instead of a half-open WebSocket.
func (pump *codexWSPump) handler() http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if !pump.authorized(request) {
			writer.WriteHeader(http.StatusUnauthorized)
			return
		}
		ctx, cancel := context.WithTimeout(request.Context(), codexWSPumpHandshakeBudget)
		defer cancel()
		conn, err := pump.dial(ctx, "")
		if err != nil {
			writer.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		daemon, err := codex.DialWebSocketOver(ctx, conn, "ws://localhost/", nil)
		if err != nil {
			writer.WriteHeader(http.StatusBadGateway)
			return
		}
		client, err := codex.UpgradeWebSocket(writer, request)
		if err != nil {
			daemon.Terminate()
			return
		}
		var relay *cliRelay
		if pid := cliPumpPeer(request); pid > 4 {
			relay = &cliRelay{book: &pump.selections, pid: pid, connected: time.Now()}
			defer relay.close()
		}
		pump.relay(client, daemon, relay)
	})
}

// authorized checks the bearer credential in constant time.
func (pump *codexWSPump) authorized(request *http.Request) bool {
	const prefix = "Bearer "
	value := request.Header.Get("Authorization")
	if len(value) <= len(prefix) || !strings.EqualFold(value[:len(prefix)], prefix) {
		return false
	}
	provided := value[len(prefix):]
	if len(provided) != len(pump.token) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(pump.token)) == 1
}

// relay carries whole messages between both legs until either side ends, then
// terminates the pair so the remaining pipe observes a closed transport and
// exits. Both pipes run as goroutines and signal a buffered channel, so the
// winner is never blocked by the loser.
func (pump *codexWSPump) relay(client, daemon *codex.WebSocket, relay *cliRelay) {
	finished := make(chan struct{}, 2)
	go func() {
		pump.pipe(daemon, client, relay.response)
		finished <- struct{}{}
	}()
	go func() {
		pump.pipe(client, daemon, relay.request)
		finished <- struct{}{}
	}()
	<-finished
	client.Terminate()
	daemon.Terminate()
}

func (pump *codexWSPump) pipe(from, to *codex.WebSocket, observe func([]byte)) error {
	for {
		message, err := from.ReadMessage()
		if err != nil {
			return err
		}
		observe(message)
		if err := to.WriteText(message); err != nil {
			return err
		}
	}
}

// standalonePumpSocket resolves the daemon control socket this gateway relays:
// the explicit configuration wins, then the selected user's well-known socket.
// An empty result skips the pump; nothing here ever starts a daemon.
func standalonePumpSocket(config map[string]any, sid string) (string, error) {
	socket, err := configuredDaemonSocket(config)
	if err != nil {
		return "", err
	}
	if socket != "" {
		return socket, nil
	}
	// There is no elevated Windows-terminal relay to publish on Linux.
	if runtime.GOOS != "windows" {
		return "", nil
	}
	if sid != "" {
		return discoveredDaemonSocket(nativeHome(sid)), nil
	}
	return discoveredDaemonSocket(codexHome), nil
}
