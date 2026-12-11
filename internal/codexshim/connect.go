package codexshim

import (
	"context"
	"errors"
	"io/fs"
	"time"

	"github.com/newo-ether/filo/internal/codex"
)

// ErrNoRuntimeFile reports the ordinary absent case: no shim published a
// rendezvous, so every caller must keep its default behavior.
var ErrNoRuntimeFile = errors.New("No Codex Desktop shim runtime file is published")

// Rendezvous is one published shim endpoint together with the joined host.
// The record names the shim's own process and executable, which a caller
// needs for lifetime checks and diagnostics beyond the transport itself.
type Rendezvous struct {
	Record RuntimeRecord
	Host   *codex.CodexHost
}

// DiscoverLatest reads every candidate runtime location and returns the newest
// published record without joining it. A caller watches the published identity
// this way to notice a republished rendezvous (a restarted Desktop) without
// paying a connection on every poll.
func DiscoverLatest() (RuntimeRecord, bool) {
	var best RuntimeRecord
	found := false
	for _, path := range CandidateRuntimePaths() {
		record, err := Discover(path)
		if err != nil {
			continue
		}
		if !found || record.StartedAt > best.StartedAt {
			best, found = record, true
		}
	}
	return best, found
}

// JoinDefault probes every candidate runtime location and joins the newest
// published shim. A sandboxed Desktop writes into its package-redirected
// LOCALAPPDATA, which only the Packages glob reveals to this process, so a
// single default path is not enough.
func JoinDefault(ctx context.Context, timeout time.Duration) (*Rendezvous, error) {
	var best RuntimeRecord
	found := false
	for _, path := range CandidateRuntimePaths() {
		record, err := Discover(path)
		if err != nil {
			continue
		}
		if !found || record.StartedAt > best.StartedAt {
			best, found = record, true
		}
	}
	if !found {
		return nil, ErrNoRuntimeFile
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	host, err := codex.ConnectCodexHost(ctx, best.URL(), codex.HostOptions{
		Token:   &best.Token,
		Timeout: timeout,
	})
	if err != nil {
		return nil, err
	}
	return &Rendezvous{Record: best, Host: host}, nil
}

// Join discovers one published runtime record and joins its endpoint as a
// second client. Only a complete record plus a successful authenticated
// WebSocket handshake yields a rendezvous; every failure leaves nothing open,
// and a missing record is ErrNoRuntimeFile rather than an error condition for
// the caller's default path.
func Join(ctx context.Context, path string, timeout time.Duration) (*Rendezvous, error) {
	record, err := Discover(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ErrNoRuntimeFile
		}
		return nil, err
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	host, err := codex.ConnectCodexHost(ctx, record.URL(), codex.HostOptions{
		Token:   &record.Token,
		Timeout: timeout,
	})
	if err != nil {
		return nil, err
	}
	return &Rendezvous{Record: record, Host: host}, nil
}
