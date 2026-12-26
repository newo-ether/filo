package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/codex"
	"github.com/newo-ether/filo/internal/codexshim"
)

// The desktop transport supervisor adopts one native endpoint: it prefers the
// published Codex Desktop shim, falls back to the configured auxiliary
// app-server, and rejoins after a transport loss. These tests drive the
// supervisor against fake WebSocket endpoints and a scripted probe, so they
// never touch the real Desktop or the machine's published rendezvous.

// startFakeAppServer serves one app-server WebSocket endpoint that the legacy
// fallback dials without a credential (requireAuth false) or a token-gated
// endpoint (requireAuth true). It reuses the fake shim socket handler so the
// legacy and shim transports share one wire.
func startFakeAppServer(t *testing.T, requireAuth bool) (string, *fakeShimServer) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("bind the fake app-server endpoint: %v", err)
	}
	token := strings.Repeat("a1", 32)
	fake := &fakeShimServer{}
	fake.server = &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if requireAuth && request.Header.Get("Authorization") != "Bearer "+token {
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
	t.Cleanup(fake.stop)
	return fmt.Sprintf("ws://127.0.0.1:%d", listener.Addr().(*net.TCPAddr).Port), fake
}

// publishFakeRendezvous writes one fake shim record and returns the runtime
// path a probe joins.
func publishFakeRendezvous(t *testing.T, record codexshim.RuntimeRecord) string {
	t.Helper()
	runtimePath := filepath.Join(t.TempDir(), codexshim.RuntimeFileName)
	if err := codexshim.WriteRuntime(runtimePath, record); err != nil {
		t.Fatalf("publish the fake rendezvous: %v", err)
	}
	return runtimePath
}

// joinRuntimePath builds the probe a transport uses to join one published
// rendezvous.
func joinRuntimePath(runtimePath string) func(context.Context, time.Duration) (*codexshim.Rendezvous, error) {
	return func(ctx context.Context, timeout time.Duration) (*codexshim.Rendezvous, error) {
		return codexshim.Join(ctx, runtimePath, timeout)
	}
}

// TestShimTransportPrefersThePublishedShim pins the preference: with a
// rendezvous published, the supervisor adopts the shim endpoint and never
// consults a fallback.
func TestShimTransportPrefersThePublishedShim(t *testing.T) {
	record, fake := startFakeShimServer(t)
	runtimePath := publishFakeRendezvous(t, record)
	transport := newShimTransport(joinRuntimePath(runtimePath), "", 2*time.Second)
	defer transport.close()
	if err := transport.acquire(context.Background()); err != nil {
		t.Fatalf("acquire the shim endpoint: %v", err)
	}
	if transport.current() == nil {
		t.Fatal("the supervisor adopted no host")
	}
	if transport.source != "shim" {
		t.Fatalf("transport source = %q, want shim", transport.source)
	}
	if state := transport.status().State; state != "connected" {
		t.Fatalf("status state = %q, want connected", state)
	}
	if fake.connectionCount() < 1 {
		t.Fatal("the shim endpoint was never joined")
	}
}

// TestShimTransportFallsBackToTheAuxiliaryAppServer pins the ordinary
// fallback: with no published rendezvous the supervisor adopts the configured
// legacy endpoint.
func TestShimTransportFallsBackToTheAuxiliaryAppServer(t *testing.T) {
	legacyURL, _ := startFakeAppServer(t, false)
	transport := newShimTransport(noShimProbe, legacyURL, 2*time.Second)
	defer transport.close()
	if err := transport.acquire(context.Background()); err != nil {
		t.Fatalf("acquire the legacy endpoint: %v", err)
	}
	if transport.source != "legacy" {
		t.Fatalf("transport source = %q, want legacy", transport.source)
	}
	if state := transport.status().State; state != "connected" {
		t.Fatalf("status state = %q, want connected", state)
	}
}

// TestShimTransportAttemptsReportTheMostInformativeCode pins the diagnostic
// codes: a stale rendezvous outranks a plain miss, and an unreachable fallback
// does not upgrade a plain miss to stale.
func TestShimTransportAttemptsReportTheMostInformativeCode(t *testing.T) {
	dead := "ws://127.0.0.1:1"
	brokenShim := func(context.Context, time.Duration) (*codexshim.Rendezvous, error) {
		return nil, errors.New("rendezvous refused")
	}
	for _, test := range []struct {
		name     string
		probe    func(context.Context, time.Duration) (*codexshim.Rendezvous, error)
		legacy   string
		wantCode string
	}{
		{"plain miss without fallback", noShimProbe, "", shimTransportUnavailableCode},
		{"stale rendezvous without fallback", brokenShim, "", shimTransportStaleCode},
		{"stale rendezvous with dead fallback", brokenShim, dead, shimTransportStaleCode},
		{"plain miss with dead fallback", noShimProbe, dead, shimTransportUnavailableCode},
	} {
		t.Run(test.name, func(t *testing.T) {
			transport := newShimTransport(test.probe, test.legacy, 2*time.Second)
			defer transport.close()
			host, source, _, code := transport.attempt(context.Background())
			if host != nil || source != "" {
				t.Fatalf("attempt adopted host %v from %q", host, source)
			}
			if code != test.wantCode {
				t.Fatalf("code = %q, want %q", code, test.wantCode)
			}
		})
	}
}

// TestShimTransportAcquireRefusesWhenNothingIsReachable pins the startup gate:
// a helper whose shim and fallback are both absent refuses to open its HTTP
// surface.
func TestShimTransportAcquireRefusesWhenNothingIsReachable(t *testing.T) {
	transport := newShimTransport(noShimProbe, "ws://127.0.0.1:1", 2*time.Second)
	defer transport.close()
	if err := transport.acquire(context.Background()); err == nil {
		t.Fatal("acquire admitted an unreachable desktop")
	}
	if state := transport.status().State; state == "connected" {
		t.Fatalf("status after a refusal = %q", state)
	}
}

// TestShimTransportRejoinsAfterTransportLoss pins the supervision: when the
// native endpoint drops the socket the supervisor retires the dead client and
// rejoins the still-published rendezvous on its own.
func TestShimTransportRejoinsAfterTransportLoss(t *testing.T) {
	record, fake := startFakeShimServer(t)
	runtimePath := publishFakeRendezvous(t, record)
	transport := newShimTransport(joinRuntimePath(runtimePath), "", 2*time.Second)
	defer transport.close()
	if err := transport.acquire(context.Background()); err != nil {
		t.Fatalf("acquire the shim endpoint: %v", err)
	}
	first := transport.current()
	go transport.run()
	// Drop the connection server-side: the closed handler wakes the supervisor,
	// which retires the transport and rejoins the still-published endpoint.
	fake.dropSockets()
	connections := &desktopConnections{transport: transport}
	waitForCondition(t, 20*time.Second, "adoption of a new socket for the same shim", func() bool {
		return fake.connectionCount() >= 2 && transport.current() != first && connections.current(record)
	})
	if transport.status().State != "connected" {
		t.Fatal("rejoined shim is offline")
	}
}

// TestShimTransportUpgradesFromLegacyToShim pins the self-healing after a
// Desktop restart: while the supervisor runs on the legacy endpoint it keeps
// re-probing the shim, and the moment one answers it retires the legacy
// client and adopts the fresh shim without any manual action.
func TestShimTransportUpgradesFromLegacyToShim(t *testing.T) {
	legacyURL, _ := startFakeAppServer(t, false)
	record, shimFake := startFakeShimServer(t)
	runtimePath := publishFakeRendezvous(t, record)
	var published atomic.Bool
	probe := func(ctx context.Context, timeout time.Duration) (*codexshim.Rendezvous, error) {
		if !published.Load() {
			return nil, codexshim.ErrNoRuntimeFile
		}
		return codexshim.Join(ctx, runtimePath, timeout)
	}
	transport := newShimTransport(probe, legacyURL, 2*time.Second)
	transport.discover = func() (codexshim.RuntimeRecord, bool) {
		record, err := codexshim.Discover(runtimePath)
		if err != nil {
			return codexshim.RuntimeRecord{}, false
		}
		return record, true
	}
	defer transport.close()
	if err := transport.acquire(context.Background()); err != nil {
		t.Fatalf("acquire the legacy endpoint: %v", err)
	}
	if transport.source != "legacy" {
		t.Fatalf("transport source = %q, want legacy", transport.source)
	}
	go transport.run()
	// The shim appears only after the supervisor already fell back, exactly
	// like a Desktop that restarts underneath a legacy connection.
	published.Store(true)
	waitForCondition(t, 30*time.Second, "the upgrade onto the shim", func() bool {
		return transport.isShim()
	})
	if shimFake.connectionCount() < 1 {
		t.Fatal("the shim endpoint was never joined after the upgrade")
	}
	if state := transport.status().State; state != "connected" {
		t.Fatalf("status after the upgrade = %q, want connected", state)
	}
}

// TestShimTransportReconnectsWhenTheRecordChanges pins the record watch: a
// republished rendezvous (a new shim process, port or start time) wakes the
// supervisor off an open shim connection and onto the fresh endpoint.
func TestShimTransportReconnectsWhenTheRecordChanges(t *testing.T) {
	record, first := startFakeShimServer(t)
	runtimePath := publishFakeRendezvous(t, record)
	transport := newShimTransport(joinRuntimePath(runtimePath), "", 2*time.Second)
	transport.discover = func() (codexshim.RuntimeRecord, bool) {
		record, err := codexshim.Discover(runtimePath)
		if err != nil {
			return codexshim.RuntimeRecord{}, false
		}
		return record, true
	}
	defer transport.close()
	if err := transport.acquire(context.Background()); err != nil {
		t.Fatalf("acquire the shim endpoint: %v", err)
	}
	go transport.run()
	waitForCondition(t, 10*time.Second, "the first join", func() bool {
		return first.connectionCount() >= 1
	})
	// Publish a second, newer record pointing at a different endpoint while
	// the first connection stays open, the way a Desktop update republishes
	// the rendezvous without dropping the helper's socket.
	replacement, second := startFakeShimServer(t)
	replacement.StartedAt = time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	if err := codexshim.WriteRuntime(runtimePath, replacement); err != nil {
		t.Fatalf("republish the rendezvous: %v", err)
	}
	// The server counts the WebSocket upgrade before the initialize reply.
	// Wait for the same authenticated record that Desktop control requires.
	connections := &desktopConnections{transport: transport}
	waitForCondition(t, 30*time.Second, "adoption of the republished shim", func() bool {
		return second.connectionCount() >= 1 && connections.current(replacement)
	})
	if connections.current(record) || transport.adapterStatus().State != "connected" {
		t.Fatal("the new shim did not replace the original owner")
	}
}

// A successful handshake can finish just as the helper shuts down. Neither
// the retired socket nor a late replacement may keep the source online.
func TestShimTransportRejectsLateJoinAfterRetirement(t *testing.T) {
	record, _ := startFakeShimServer(t)
	join := joinRuntimePath(publishFakeRendezvous(t, record))
	transport := newShimTransport(join, "", 2*time.Second)
	defer transport.close()
	if err := transport.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	transport.retire()
	if transport.adapterStatus().State == "connected" {
		t.Error("retired transport still advertises a connection during rejoin")
	}
	transport.probe = func(ctx context.Context, timeout time.Duration) (*codexshim.Rendezvous, error) {
		next, err := join(ctx, timeout)
		if err != nil {
			t.Fatalf("replacement handshake: %v", err)
		}
		transport.close()
		return next, nil
	}
	if err := transport.acquire(context.Background()); err == nil || transport.current() != nil ||
		transport.status().State == "connected" {
		t.Fatal("a completed join brought the stopped transport back online")
	}
}

// TestShimTransportPeripheralPortsRefuseWithoutAHost pins the read surface:
// every peripheral port refuses while no host is adopted, instead of dialling
// a stale endpoint.
func TestShimTransportPeripheralPortsRefuseWithoutAHost(t *testing.T) {
	transport := newShimTransport(noShimProbe, "", 2*time.Second)
	defer transport.close()
	if _, err := transport.metadata(); err == nil {
		t.Fatal("metadata resolved without a host")
	}
	if _, err := transport.usage(context.Background()); err == nil {
		t.Fatal("usage resolved without a host")
	}
	if _, err := transport.historyReader()(context.Background(), "", "", "", false, nil); err == nil {
		t.Fatal("a history read resolved without a host")
	}
	port := shimTransportMetadata{transport: transport}
	if _, err := port.Models(); err == nil {
		t.Fatal("models resolved without a host")
	}
	if err := port.PrepareShutdown(); err == nil {
		t.Fatal("prepare shutdown resolved without a host")
	}
}

// A local Close may synchronously notify the closed handler while it owns
// CodexHost.closeOnce. A stale notification also must not retire a newer host.
func TestShimTransportRetiresExactlyOnceAcrossReplacementAndStop(t *testing.T) {
	url, _ := startFakeAppServer(t, false)
	transport := newShimTransport(noShimProbe, url, 2*time.Second)
	if err := transport.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	next, err := codex.ConnectCodexHost(context.Background(), url, codex.HostOptions{Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	transport.signal <- struct{}{} // previous connection closed just before adoption
	done := make(chan struct{})
	go func() {
		transport.adopt(next, "legacy", codexshim.RuntimeRecord{})
		transport.close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("retirement blocked re-entering the host close callback")
	}
	select {
	case <-transport.signal:
		t.Fatal("retired connection woke the new owner")
	default:
	}
}
