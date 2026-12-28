package service

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"time"
)

// The owning user selects a local app, never an arbitrary URL. Verify the
// actual loopback TCP peer before any app credential leaves the worker.
// Connections cannot be reused after a native process or account change.
type nativePeer struct {
	origin string
	pid    uint32
}
type nativePeerKey struct{}

func loopbackOrigin(port uint16) string {
	return "http://127.0.0.1:" + strconv.Itoa(int(port))
}
func (p nativePeer) context(ctx context.Context) context.Context {
	return context.WithValue(ctx, nativePeerKey{}, p)
}
func localApplicationClient(executables ...string) *http.Client {
	return pinnedApplicationClient(func(_ context.Context, c net.Conn, pid uint32) (net.Conn, error) {
		return validatedApplicationConnection(c, pid, executables...)
	})
}

func pinnedApplicationClient(verify func(context.Context, net.Conn, uint32) (net.Conn, error)) *http.Client {
	dialer := &net.Dialer{Timeout: time.Second}
	transport := &http.Transport{DisableKeepAlives: true, MaxConnsPerHost: 10,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			peer, ok := ctx.Value(nativePeerKey{}).(nativePeer)
			if !ok || peer.pid == 0 || "http://"+addr != peer.origin {
				return nil, sourceAccessChanged()
			}
			c, err := dialer.DialContext(ctx, "tcp4", addr)
			if err != nil {
				return nil, err
			}
			return verify(ctx, c, peer.pid)
		}}
	return &http.Client{Transport: transport, Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
