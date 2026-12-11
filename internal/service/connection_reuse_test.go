package service

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// countingListener wraps one TCP listener and counts accepted connections, so a
// test can prove the gateway reuses a single helper connection instead of paying
// a fresh handshake for every call.
type countingListener struct {
	net.Listener
	accepts *atomic.Int32
}

// Accept counts one admitted connection before returning it.
func (listener *countingListener) Accept() (net.Conn, error) {
	conn, err := listener.Listener.Accept()
	if err == nil {
		listener.accepts.Add(1)
	}
	return conn, err
}

// TestUserWorkerReusesTheHelperConnection pins the gateway-to-helper transport
// reuse: two sequential calls over one loopback worker must share one accepted
// TCP connection. The production client is the package-shared userWorkerHTTPClient
// whose default transport keeps the helper connection alive, so the second call
// is served from the idle pool and never dials again.
func TestUserWorkerReusesTheHelperConnection(t *testing.T) {
	var accepts atomic.Int32
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	counting := &countingListener{Listener: listener, accepts: &accepts}
	handler := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"adapters":[]}`))
	})
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 2 * time.Second}
	go func() { _ = server.Serve(counting) }()
	t.Cleanup(func() { _ = server.Close() })

	worker, err := NewUserWorker("http://"+listener.Addr().String(),
		StaticUserWorkerToken(strings.Repeat("a", 64)), nil, "", DefaultUserWorkerTimeouts)
	if err != nil {
		t.Fatalf("new worker: %v", err)
	}
	defer worker.Close()

	for i := 0; i < 2; i++ {
		if _, err := worker.call(context.Background(), "/v1/info", nil); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if got := accepts.Load(); got != 1 {
		t.Fatalf("accepted connections = %d, want 1: the second call must reuse the pooled helper connection", got)
	}
}
