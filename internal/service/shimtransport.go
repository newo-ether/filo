package service

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/newo-ether/filo/internal/codex"
	"github.com/newo-ether/filo/internal/codexshim"
	"github.com/newo-ether/filo/internal/history"
	"github.com/newo-ether/filo/internal/nativejson"
	"github.com/newo-ether/filo/internal/protocol"
)

// The desktop native transport supervisor owns the one authenticated client the
// user helper keeps against its native owner. The Codex Desktop shim publishes
// its rendezvous while Desktop runs, so the shim endpoint is preferred; the
// configured auxiliary app-server URL is the ordinary fallback, and the
// supervisor re-discovers after every transport loss. Losing the transport ends
// only this client's socket and never signals a native process.
const (
	// shimTransportPollInterval separates two acquisitions while no endpoint is
	// adopted, so a Desktop that starts later is still discovered.
	shimTransportPollInterval = 2 * time.Second
	// shimTransportUpgradeMin is the first watchdog delay while a transport is
	// adopted: the legacy endpoint is re-probed for the shim, and the shim is
	// re-checked against the published record.
	shimTransportUpgradeMin = 5 * time.Second
	// shimTransportUpgradeMax bounds the backoff of repeated failed upgrade
	// probes while the supervisor stays on the legacy endpoint.
	shimTransportUpgradeMax = 30 * time.Second
	// shimTransportJoinTimeout bounds one shim rendezvous join, including its
	// initialize handshake.
	shimTransportJoinTimeout = 10 * time.Second
	// shimTransportUnavailableCode reports that neither the shim nor the
	// configured auxiliary endpoint could be reached.
	shimTransportUnavailableCode = "desktop_native_unavailable"
	// shimTransportStaleCode reports a published rendezvous whose endpoint
	// refused the join while no fallback endpoint exists.
	shimTransportStaleCode = "shim_endpoint_unreachable"
	// shimTransportUnavailable is the plain error of a lost desktop port.
	shimTransportUnavailable = "Desktop native connection is unavailable"
)

// shimTransport is one supervised desktop native transport. A nil probe field
// keeps the default shim discovery; tests name a scripted probe.
type shimTransport struct {
	probe func(context.Context, time.Duration) (*codexshim.Rendezvous, error)
	// discover re-reads the newest published record without joining; tests
	// name a scripted path so the watchdog never sees the machine's real
	// rendezvous.
	discover func() (codexshim.RuntimeRecord, bool)
	legacy   string
	// timeout bounds both one shim join and one legacy dial.
	timeout time.Duration

	mu     sync.Mutex
	host   *codex.CodexHost
	source string
	// record is the published rendezvous identity of the adopted shim. The
	// watchdog re-reads it so a republished endpoint (a restarted Desktop with
	// a new shim process, port or start time) forces a reconnect onto the
	// fresh shim instead of keeping a stale-but-open legacy or shim socket.
	record     codexshim.RuntimeRecord
	haveRecord bool
	state      string
	code       string
	stopped    bool
	signal     chan struct{}
	ctx        context.Context
	cancel     context.CancelFunc
	// models caches the native catalog reads of this transport so a model-menu
	// open never waits on a paginated model/list walk. The cache entry is keyed
	// by the adopted host, so a transport swap or loss invalidates it.
	models *modelCatalogCache
}

// modelCatalogTTL bounds how long one catalog entry answers without a refresh.
// The catalog changes only when models are published, and a stale entry still
// answers immediately while a background refresh runs, so the TTL only limits
// freshness, never click latency.
const modelCatalogTTL = 10 * time.Second

func newShimTransport(probe func(context.Context, time.Duration) (*codexshim.Rendezvous, error),
	legacyURL string, timeout time.Duration) *shimTransport {
	if probe == nil {
		probe = codexshim.JoinDefault
	}
	if timeout <= 0 {
		timeout = shimTransportJoinTimeout
	}
	ctx, cancel := context.WithCancel(context.Background())
	t := &shimTransport{probe: probe, discover: codexshim.DiscoverLatest,
		legacy: legacyURL, timeout: timeout,
		state: "disconnected", code: shimTransportUnavailableCode, signal: make(chan struct{}, 1), ctx: ctx, cancel: cancel}
	t.models = newModelCatalogCache(modelCatalogTTL,
		func(ctx context.Context) ([]protocol.Model, error) {
			host := t.current()
			if host == nil {
				return nil, errors.New(shimTransportUnavailable)
			}
			return codex.NewNativeMetadata(host.Rpc).Models()
		},
		func() any { return t.current() })
	return t
}

// acquire adopts one endpoint synchronously and blocks until it succeeds or the
// context ends. Startup uses it so a refused credential or a dead endpoint
// still refuses the helper before its HTTP surface opens.
func (t *shimTransport) acquire(ctx context.Context) error {
	host, source, record, code := t.attempt(ctx)
	if host == nil {
		t.setState("", code)
		return errors.New(t.diagnostic(code))
	}
	if !t.adopt(host, source, record) {
		return context.Canceled
	}
	return nil
}

// run keeps one adopted transport alive: after every close it re-discovers,
// preferring the shim whenever a rendezvous is published again. While an
// endpoint is adopted a watchdog re-probes the shim from the legacy endpoint
// (so a Desktop restart upgrades the transport back onto the shim) and
// re-reads the published record on the shim (so a republished endpoint forces
// a reconnect onto the fresh shim).
func (t *shimTransport) run() {
	delay := shimTransportUpgradeMin
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		if t.isStopped() {
			return
		}
		if t.current() == nil {
			host, source, record, code := t.attempt(t.ctx)
			if host == nil {
				t.setState("unavailable", code)
				select {
				case <-t.ctx.Done():
					return
				case <-time.After(shimTransportPollInterval):
				}
				continue
			}
			if !t.adopt(host, source, record) {
				return
			}
			delay = shimTransportUpgradeMin
			resetTransportTimer(timer, delay)
		}
		select {
		case <-t.ctx.Done():
			t.retire()
			return
		case <-t.signal:
			t.retire()
		case <-timer.C:
			delay = t.watchdog(delay)
			resetTransportTimer(timer, delay)
		}
	}
}

// watchdog runs once per tick while a transport is adopted and returns the
// delay of the next tick. On the legacy endpoint it re-probes the shim with
// doubling backoff and upgrades onto it as soon as one answers. On the shim it
// re-reads the published record without connecting, and a changed identity
// wakes the supervisor so it retires the stale client and rejoins the fresh
// rendezvous. A missing record never forces anything: the close handler owns
// the death of an adopted endpoint.
func (t *shimTransport) watchdog(delay time.Duration) time.Duration {
	if t.isStopped() || t.current() == nil || t.probe == nil {
		return delay
	}
	switch t.sourceOf() {
	case "legacy":
		ctx, cancel := context.WithTimeout(t.ctx, t.timeout)
		defer cancel()
		rendezvous, err := t.probe(ctx, t.timeout)
		if err != nil || rendezvous == nil || rendezvous.Host == nil {
			next := delay * 2
			if next > shimTransportUpgradeMax {
				next = shimTransportUpgradeMax
			}
			return next
		}
		t.retire()
		t.adopt(rendezvous.Host, "shim", rendezvous.Record)
		return shimTransportUpgradeMin
	case "shim":
		record, found := t.discover()
		if !found {
			return delay
		}
		t.mu.Lock()
		changed := !sameRuntimeRecord(record, t.record)
		t.mu.Unlock()
		if changed {
			select {
			case t.signal <- struct{}{}:
			default:
			}
		}
	}
	return delay
}

func (t *shimTransport) sourceOf() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.source
}

func sameRuntimeRecord(a, b codexshim.RuntimeRecord) bool {
	return a.Port == b.Port && a.PID == b.PID && a.Token == b.Token &&
		a.CodexPath == b.CodexPath && a.StartedAt == b.StartedAt
}

// resetTransportTimer arms one watchdog delay, draining a tick that already
// fired so Reset never delivers a stale wake.
func resetTransportTimer(timer *time.Timer, delay time.Duration) {
	timer.Stop()
	select {
	case <-timer.C:
	default:
	}
	timer.Reset(delay)
}

// attempt tries the shim rendezvous first and the configured auxiliary endpoint
// second. It reports the adopted host, its source name, the published shim
// record of a shim adoption, and on failure the diagnostic code of the most
// informative refusal.
func (t *shimTransport) attempt(ctx context.Context) (*codex.CodexHost, string, codexshim.RuntimeRecord, string) {
	stale := false
	if t.probe != nil {
		rendezvous, err := t.probe(ctx, t.timeout)
		if err == nil && rendezvous != nil && rendezvous.Host != nil {
			return rendezvous.Host, "shim", rendezvous.Record, ""
		}
		stale = err != nil && !errors.Is(err, codexshim.ErrNoRuntimeFile)
	}
	if t.legacy != "" {
		host, err := codex.ConnectCodexHost(ctx, t.legacy, codex.HostOptions{
			Timeout:     t.timeout,
			PacketLimit: nativejson.MaxRetainedBytes,
		})
		if err == nil {
			return host, "legacy", codexshim.RuntimeRecord{}, ""
		}
	}
	if stale {
		return nil, "", codexshim.RuntimeRecord{}, shimTransportStaleCode
	}
	return nil, "", codexshim.RuntimeRecord{}, shimTransportUnavailableCode
}

// adopt installs the transport handlers of one host and replaces the previous
// one. The closed handler only wakes the supervisor; retirement happens on its
// goroutine so a socket replacement cannot receive a stale wake.
func (t *shimTransport) adopt(host *codex.CodexHost, source string, record codexshim.RuntimeRecord) bool {
	t.mu.Lock()
	if t.stopped {
		// Shutdown won the race with a successful handshake.
		t.mu.Unlock()
		host.Close()
		return false
	}
	previous := t.host
	// A loss notification queued while the next socket was opening belongs
	// to the previous host. Its handler also holds mu when signaling.
	select {
	case <-t.signal:
	default:
	}
	// Desktop ownership checks must see the record for this exact socket.
	t.host, t.source = host, source
	t.record, t.haveRecord = record, source == "shim"
	t.mu.Unlock()
	host.Rpc.SetHandlers(func(packet map[string]any) {
		if !codex.NativeInteraction(packet["method"]) && packet["method"] != "item/permissions/requestApproval" {
			_ = host.Rpc.RejectRequest(packet["id"], standaloneApprovalRefusal)
		}
	}, nil)
	host.Rpc.SetClosedHandler(func(error) {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.host != host {
			// adopt and retire own disposal. Close can synchronously notify
			// this handler while still holding the host's sync.Once.
			return
		}
		select {
		case t.signal <- struct{}{}:
		default:
		}
	})
	if previous != nil {
		previous.Close()
	}
	// Warm the catalog cache so the first model-menu open after a transport
	// adoption or swap does not pay the native walk. Failures are irrelevant:
	// the next read fetches cold.
	go func() { _, _ = t.models.get(context.Background()) }()
	return true
}

// retire clears the adopted host and closes exactly that socket.
func (t *shimTransport) retire() {
	t.mu.Lock()
	host := t.host
	t.host, t.source = nil, ""
	t.record, t.haveRecord = codexshim.RuntimeRecord{}, false
	t.state, t.code = "disconnected", shimTransportUnavailableCode
	t.mu.Unlock()
	if host != nil {
		host.Close()
	}
}

func (t *shimTransport) current() *codex.CodexHost {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.host
}

func (t *shimTransport) isStopped() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.stopped
}

// isShim reports whether the adopted endpoint is the Codex Desktop shim, whose
// native app-server Desktop itself owns. A legacy auxiliary endpoint is never
// a shim, and no adopted endpoint at all is not either.
func (t *shimTransport) isShim() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.host != nil && t.source == "shim"
}

func (t *shimTransport) setState(state, code string) {
	t.mu.Lock()
	if state != "" {
		t.state = state
	}
	t.code = code
	t.mu.Unlock()
}

func (t *shimTransport) diagnostic(code string) string {
	if code == shimTransportStaleCode {
		return "The published Codex Desktop shim endpoint refused the connection"
	}
	return shimTransportUnavailable
}

// status reports one desktop transport state in the /v1/info shape.
func (t *shimTransport) status() DesktopStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.host != nil && !t.stopped {
		return DesktopStatus{State: "connected"}
	}
	value := DesktopStatus{State: t.state}
	if t.code != "" {
		message := t.code
		value.Error = &message
	}
	return value
}

// adapterStatus reports one desktop adapter state for the adapter descriptor.
func (t *shimTransport) adapterStatus() AdapterStatus {
	value := t.status()
	return AdapterStatus{State: value.State, Error: value.Error}
}

// close stops the supervisor and releases the adopted socket.
func (t *shimTransport) close() {
	t.mu.Lock()
	t.stopped = true
	t.mu.Unlock()
	t.cancel()
	t.retire()
}

// metadata returns the native metadata port of the adopted transport. Every
// read resolves the current host, so a transport swap needs no rebuild of the
// session surface that consumes this port.
func (t *shimTransport) metadata() (*codex.NativeMetadata, error) {
	host := t.current()
	if host == nil {
		return nil, errors.New(shimTransportUnavailable)
	}
	return codex.NewNativeMetadata(host.Rpc), nil
}

// usage reads the selected original account through the adopted transport.
func (t *shimTransport) usage(context.Context) (protocol.AccountUsage, error) {
	metadata, err := t.metadata()
	if err != nil {
		return protocol.AccountUsage{}, err
	}
	return metadata.Usage()
}

// historyReader returns the bounded native history reader of the adopted
// transport. It never attaches, resumes, acquires a writer or starts a process.
func (t *shimTransport) historyReader() history.NativeReader {
	return func(ctx context.Context, home, id, cursor string, activity bool,
		excluded []string) (protocol.ConversationPage, error) {
		host := t.current()
		if host == nil {
			return protocol.ConversationPage{}, errors.New(shimTransportUnavailable)
		}
		return nativeHistoryReader(host)(ctx, home, id, cursor, activity, excluded)
	}
}

// shimTransportMetadata adapts the supervised transport to the peripheral
// metadata port of one session surface.
type shimTransportMetadata struct{ transport *shimTransport }

var _ liveThreadMetadata = shimTransportMetadata{}

// Forward read-only catalog queries to the currently adopted Desktop host.
func (port shimTransportMetadata) LoadedThreads() ([]protocol.Session, error) {
	metadata, err := port.transport.metadata()
	if err != nil {
		return nil, err
	}
	return metadata.LoadedThreads()
}

func (port shimTransportMetadata) ThreadRuntime(id string) (*protocol.Runtime, error) {
	metadata, err := port.transport.metadata()
	if err != nil {
		return nil, err
	}
	return metadata.ThreadRuntime(id)
}

func (port shimTransportMetadata) Models() ([]protocol.Model, error) {
	return port.transport.models.get(context.Background())
}

func (port shimTransportMetadata) Rename(id, name string) (protocol.Session, error) {
	metadata, err := port.transport.metadata()
	if err != nil {
		return protocol.Session{}, err
	}
	return metadata.Rename(id, name)
}

func (port shimTransportMetadata) Archive(id string) (string, error) {
	metadata, err := port.transport.metadata()
	if err != nil {
		return "", err
	}
	return metadata.Archive(id)
}

func (port shimTransportMetadata) PrepareShutdown() error {
	metadata, err := port.transport.metadata()
	if err != nil {
		return err
	}
	return metadata.PrepareShutdown()
}
