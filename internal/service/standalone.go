package service

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/newo-ether/filo/internal/codexshim"
	"github.com/newo-ether/filo/internal/history"
	"github.com/newo-ether/filo/internal/protocol"
	"github.com/newo-ether/filo/internal/uploads"
)

// The standalone gateway is a private user helper that connects to one native
// app-server URL. It owns no original desktop and keeps a private lease so two
// gateways never share a directory.
const (
	// standaloneBindRefusal rejects a configuration without an explicit
	// loopback bind and a valid port.
	standaloneBindRefusal = "Private user helper requires a loopback bind and valid port"
	// standaloneTokenRefusal rejects a credential that is not 256 bits of
	// hexadecimal.
	standaloneTokenRefusal = "Invalid standalone token"
	// standaloneLeaseRefusal rejects a lease record this gateway never wrote.
	standaloneLeaseRefusal = "Invalid gateway lease"
	// standaloneRunningRefusal refuses a second gateway on one directory.
	standaloneRunningRefusal = "Standalone gateway is already running"
	// standaloneCancelledRefusal reports a startup that a cancellation request
	// interrupted. The exit code stays 0, because the operator asked for it.
	standaloneCancelledRefusal = "Filo startup was cancelled"
	// standaloneApprovalRefusal answers every native UI request. Standalone
	// sessions have no desktop approval owner, so an unsupported request must
	// never hang.
	standaloneApprovalRefusal = "Remote approval/input is unavailable for standalone sessions"
	// standaloneDiagnosticPrefix leads the startup failure line.
	standaloneDiagnosticPrefix = "Filo standalone failed: "
	// standaloneLeaseName is the lease of one standalone directory.
	standaloneLeaseName = "gateway.pid"
	// standaloneCancellationName is the private shutdown request a launcher
	// writes when it wants this gateway to stop.
	standaloneCancellationName = "gateway.stop"
	// standalonePollInterval controls how often the helper checks for a
	// cancellation request.
	standalonePollInterval = 250 * time.Millisecond
	// standaloneIdentitySuffix marks the device of a standalone worker, which
	// keeps it distinguishable from the original desktop in /v1/info.
	standaloneIdentitySuffix = " · Filo"
	// standaloneMaximumLeasePID bounds a recorded owner to the range an
	// operating system process identifier can actually occupy.
	standaloneMaximumLeasePID = 1<<31 - 1
)

// standaloneOptions configures one standalone gateway entry point.
type standaloneOptions struct {
	// Arguments are the entry point arguments. The first one names the private
	// standalone directory; an absent argument selects the default directory
	// under the current user profile.
	Arguments []string
	// Output receives the ready record. Nil selects standard output.
	Output io.Writer
	// Error receives the one startup failure line. Nil selects standard error.
	Error io.Writer
	// ShimProbe joins the Codex Desktop shim published on this machine. Nil
	// selects the default discovery; tests running on a machine with a live
	// shim name a scripted probe so the entry point stays hermetic.
	ShimProbe func(context.Context, time.Duration) (*codexshim.Rendezvous, error)
}

// RunStandalone runs the standalone gateway entry point. It returns the process
// exit code: 0 after a requested shutdown, including a cancelled startup, and 1
// when startup failed.
func RunStandalone(arguments []string, stderr io.Writer) int {
	return runStandalone(standaloneOptions{Arguments: arguments, Error: stderr})
}

// runStandalone admits one gateway, reports its failure as one line and returns
// the exit code of the caller that claimed the shutdown.
func runStandalone(options standaloneOptions) int {
	latch := newExitLatch()
	gateway := newStandaloneGateway()
	if err := serveStandalone(options, latch, gateway); err != nil {
		writeEntryDiagnostic(options.Error, standaloneDiagnosticPrefix, err.Error())
		latch.stop(1, gateway.shutdown)
	}
	return latch.wait()
}

// standaloneReady is the one record a launcher reads from standard output.
type standaloneReady struct {
	Ready   bool      `json:"ready"`
	Mode    string    `json:"mode"`
	Address string    `json:"address"`
	Port    int       `json:"port"`
	Build   buildInfo `json:"build"`
}

// serveStandalone admits one standalone gateway and blocks until it stops. Every
// failure is returned to the caller, which owns the exit code, so a cancelled
// startup is not reported as a failure.
func serveStandalone(options standaloneOptions, latch *exitLatch, gateway *standaloneGateway) error {
	directory, err := standaloneDirectory(options.Arguments)
	if err != nil {
		return err
	}
	config, err := readEntryJSON(filepath.Join(directory, entryConfigName))
	if err != nil {
		return err
	}
	appServerURL, isText := config["appServerUrl"].(string)
	ids, err := configuredSources(config)
	if err != nil {
		return err
	}
	desktopEnabled := hasConfiguredSource(ids, codexDesktopSource)
	sid, _ := config["desktopSid"].(string)
	if _, supplied := config["desktopSid"]; supplied {
		if !validSourceAccount(sid) {
			return errors.New(systemServiceSIDRefusal)
		}
		if err := verifySourceUser(sid); err != nil {
			return err
		}
	}
	bind, port, admitted := readEntryBinding(config)
	if (desktopEnabled && !isText) || !admitted || bind != "127.0.0.1" {
		return errors.New(standaloneBindRefusal)
	}
	if err := validateSourceEndpoints(config, ids, port); err != nil {
		return err
	}
	// The pump is the elevated-terminal attach path. It fails startup like
	// every other entry step, so a broken relay configuration is never silent.
	pumpSocket, err := standalonePumpSocket(config, sid)
	if err != nil {
		return err
	}
	var pump *codexWSPump
	if pumpSocket != "" {
		pump, err = startCodexWSPump(pumpSocket)
		if err != nil {
			return err
		}
		defer pump.Close()
	}
	token, err := readEntryText(filepath.Join(directory, entryTokenName))
	if err != nil {
		return err
	}
	if !tokenPattern.MatchString(token) {
		return errors.New(standaloneTokenRefusal)
	}
	if err := claimStandaloneLease(filepath.Join(directory, standaloneLeaseName)); err != nil {
		return err
	}
	gateway.claimLease(filepath.Join(directory, standaloneLeaseName))
	// The cancellation request is observed before HTTP is open, so a launcher
	// that gave up on this gateway can always stop it.
	go pollStandaloneCancellation(directory, latch, gateway)
	changes := &sourceChanges{}
	assembly, err := assembleUserSources(config, directory, token, changes.changed)
	if err != nil {
		return err
	}
	defer assembly.close()
	if pump != nil && assembly.cliControl != nil && assembly.cliControl.sharedFactory != nil {
		factory := assembly.cliControl.sharedFactory
		factory.tui = pump.selections.observe(factory.tui)
	}
	var transport *shimTransport
	var surface *TaskSessions
	var usage func(context.Context) (protocol.AccountUsage, error)
	if desktopEnabled {
		// The Codex Desktop shim publishes its rendezvous while Desktop runs:
		// the supervisor prefers that endpoint and keeps the configured
		// auxiliary app-server URL as the ordinary fallback.
		transport = newShimTransport(options.ShimProbe, appServerURL, 0)
		allowOffline, _ := config["allowOfflineDesktop"].(bool)
		if !allowOffline || appServerURL != "" {
			if err = transport.acquire(context.Background()); err != nil {
				return err
			}
		}
		gateway.setTransport(transport)
		if latch.stopping() {
			transport.close()
			return errors.New(standaloneCancelledRefusal)
		}
		go transport.run()
		factory, err := NewTaskExecutorFactory(TaskExecutorFactoryOptions{
			Directory: filepath.Join(directory, serviceTaskDirectoryName),
			Workspace: processWorkingDirectory(),
		})
		if err != nil {
			return err
		}
		metadata := shimTransportMetadata{transport: transport}
		home := codexHome
		if sid != "" {
			home = nativeHome(sid)
		}
		connections := &desktopConnections{TaskSessionsFactory: ExecutorConnections(factory), transport: transport, home: home}
		surface = NewTaskSessionsWith(metadata,
			history.NewNativeHistory(home, transport.historyReader()), connections)
		surface.SetDefaultWorkspace(newDefaultWorkspace(home))
		// The desktop source resolves attachment identities against the very
		// upload directory the gateway owns, so both stores see one budget.
		uploadsStore, uploadErr := uploads.New(filepath.Join(directory, "uploads"))
		if uploadErr != nil {
			return uploadErr
		}
		defer uploadsStore.Close()
		gateway.setSessions(surface)
		usage = transport.usage
		if sid != "" {
			desktop := privateDesktopAdapter(surface,
				codexSourceScope(sid, home, StaticUserWorkerToken(token)), usage, transport.adapterStatus,
				transport.isShim, uploadsStore)
			assembly.adapters = orderedPrivateAdapters(ids, assembly.adapters, desktop)
		}
	}
	if latch.stopping() {
		return errors.New(standaloneCancelledRefusal)
	}
	hub := NewHub()
	defer hub.Close()
	if surface != nil {
		surface.SetChangedHandler(func(id string) {
			hub.Changed(id)
			changes.changed(codexDesktopSource, id)
		})
	}
	device, _ := os.Hostname()
	var legacy SessionAPI
	if surface != nil {
		legacy = surface
	}
	server, err := NewServer(ServerOptions{
		Sessions:         legacy,
		Adapters:         assembly.adapters,
		Usage:            usage,
		Token:            token,
		Events:           hub,
		OnShutdown:       func() { latch.stop(0, gateway.shutdown) },
		Identity:         &ServiceIdentity{SessionMode: "standalone", Device: device + standaloneIdentitySuffix},
		CreateLogPath:    filepath.Join(directory, createHelperLogName),
		TrustCreateTrace: true,
	})
	if err != nil {
		return err
	}
	changes.set(server)
	defer changes.set(nil)
	if assembly.bridge != nil {
		bridgeServer := &http.Server{Handler: assembly.bridge, ReadHeaderTimeout: entryHeaderTimeout,
			ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
		bridgeListener, err := net.Listen("tcp", assembly.bridgeAddress)
		if err != nil {
			return err
		}
		defer bridgeListener.Close()
		defer bridgeServer.Close()
		go func() { _ = bridgeServer.Serve(bridgeListener) }()
	}
	httpServer := &http.Server{Handler: server, ReadHeaderTimeout: entryHeaderTimeout, MaxHeaderBytes: 16 << 10}
	gateway.setServer(httpServer)
	_, enabled, err := gatewayTransport(config, bind)
	if err != nil {
		return err
	}
	if enabled {
		public, e := encryptedGateway(server, token)
		if e != nil {
			return e
		}
		external := &http.Server{Handler: public, ReadHeaderTimeout: entryHeaderTimeout, MaxHeaderBytes: 16 << 10}
		defer external.Close()
		defer serveTailcat(directory, external)()
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(bind, strconv.Itoa(port)))
	if err != nil {
		return err
	}
	defer func() { _ = listener.Close() }()
	go func() { _ = httpServer.Serve(listener) }()
	signals, cancelSignals := entrySignals()
	defer cancelSignals()
	go func() {
		for range signals {
			latch.stop(0, gateway.shutdown)
		}
	}()
	writeEntryRecord(options.Output, standaloneReady{
		Ready:   true,
		Mode:    "standalone",
		Address: bind,
		Port:    port,
		Build:   currentBuildInfo("helper"),
	})
	<-latch.done
	return nil
}

// standaloneGateway owns the resources of one standalone entry point, which the
// cancellation poller, the transport supervisor and the HTTP shutdown request
// release together. Every field is created after the poller starts, so each read
// goes through the holder.
type standaloneGateway struct {
	mu        sync.RWMutex
	server    *http.Server
	sessions  *TaskSessions
	transport *shimTransport
	lease     string
	polling   chan struct{}
	polled    bool
	// checking prevents overlapping cancellation request reads.
	checking atomic.Bool
}

// newStandaloneGateway prepares one holder.
func newStandaloneGateway() *standaloneGateway {
	return &standaloneGateway{polling: make(chan struct{})}
}

// claimLease records the lease this gateway wrote and must release again.
func (gateway *standaloneGateway) claimLease(lease string) {
	gateway.mu.Lock()
	gateway.lease = lease
	gateway.mu.Unlock()
}

// setTransport records the supervised desktop native transport.
func (gateway *standaloneGateway) setTransport(transport *shimTransport) {
	gateway.mu.Lock()
	gateway.transport = transport
	gateway.mu.Unlock()
}

// setSessions records the session surface, which a cancellation request may only
// drain once it exists.
func (gateway *standaloneGateway) setSessions(sessions *TaskSessions) {
	gateway.mu.Lock()
	gateway.sessions = sessions
	gateway.mu.Unlock()
}

// setServer records the HTTP server so a shutdown before `Serve` still closes it.
func (gateway *standaloneGateway) setServer(server *http.Server) {
	gateway.mu.Lock()
	gateway.server = server
	gateway.mu.Unlock()
}

// sessionSurface returns the surface if assembly already finished.
func (gateway *standaloneGateway) sessionSurface() *TaskSessions {
	gateway.mu.RLock()
	defer gateway.mu.RUnlock()
	return gateway.sessions
}

// shutdown stops the poller, closes the server, sessions and native connection,
// then releases the lease. It runs inline and permits reentrant close handlers.
func (gateway *standaloneGateway) shutdown() {
	gateway.mu.Lock()
	if !gateway.polled {
		gateway.polled = true
		close(gateway.polling)
	}
	server, sessions, transport, lease := gateway.server, gateway.sessions, gateway.transport, gateway.lease
	gateway.mu.Unlock()
	if server != nil {
		_ = server.Close()
	}
	if sessions != nil {
		sessions.Close()
	}
	if transport != nil {
		transport.close()
	}
	if lease != "" {
		_ = os.Remove(lease)
	}
}

// pollStandaloneCancellation watches the private cancellation request of one
// gateway. The launcher observes the same file before retrying, and an
// independent host ignores it.
func pollStandaloneCancellation(directory string, latch *exitLatch, gateway *standaloneGateway) {
	ticker := time.NewTicker(standalonePollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-gateway.polling:
			return
		case <-ticker.C:
		}
		if latch.stopping() || !gateway.checking.CompareAndSwap(false, true) {
			continue
		}
		if standaloneCancelled(directory, gateway) {
			latch.stop(0, gateway.shutdown)
		}
		gateway.checking.Store(false)
	}
}

// standaloneCancelled reports whether one cancellation request may stop this
// gateway. A missing request leaves it running, and so does a request that cannot
// be prepared because an auxiliary task still holds its client.
func standaloneCancelled(directory string, gateway *standaloneGateway) bool {
	if _, err := os.ReadFile(filepath.Join(directory, standaloneCancellationName)); err != nil {
		return false
	}
	surface := gateway.sessionSurface()
	if surface == nil {
		return true
	}
	return surface.PrepareShutdown(context.Background()) == nil
}

// standaloneDirectory resolves the private gateway directory. Relative arguments
// resolve against the working directory; no argument selects the default under
// the current user profile.
func standaloneDirectory(arguments []string) (string, error) {
	if len(arguments) > 0 {
		return filepath.Abs(arguments[0])
	}
	profile, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(profile, ".filo", "standalone"), nil
}

// claimStandaloneLease refuses to start when a live gateway already owns the
// lease, clears a lease whose owner is gone and claims the file exclusively.
func claimStandaloneLease(path string) error {
	body, err := os.ReadFile(path)
	switch {
	case err == nil:
		previous, valid := entryLeaseNumber(string(body))
		if !valid || previous <= 0 || previous > standaloneMaximumLeasePID {
			return errors.New(standaloneLeaseRefusal)
		}
		if processAlive(int(previous)) {
			return errors.New(standaloneRunningRefusal)
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	return writeExclusive(path, []byte(strconv.Itoa(os.Getpid())))
}

// entryLeaseNumber reads the recorded owner of one standalone lease. Only the
// decimal process identifier format written by this gateway is admitted.
func entryLeaseNumber(text string) (int64, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return 0, false
	}
	for index := 0; index < len(trimmed); index++ {
		if trimmed[index] < '0' || trimmed[index] > '9' {
			return 0, false
		}
	}
	value, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil {
		return 0, false
	}
	return value, true
}

// codexHome resolves the native home of the standalone sessions. An explicit
// CODEX_HOME wins even when empty and resolves against the working directory.
func codexHome(context.Context) (string, error) {
	if home, isSet := os.LookupEnv("CODEX_HOME"); isSet {
		return filepath.Abs(home)
	}
	profile, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Abs(filepath.Join(profile, ".codex"))
}

// processWorkingDirectory is the workspace every executor configuration records.
func processWorkingDirectory() string {
	directory, err := os.Getwd()
	if err != nil {
		return ""
	}
	return directory
}
