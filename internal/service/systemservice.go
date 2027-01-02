package service

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/newo-ether/filo/internal/history"
	"github.com/newo-ether/filo/internal/protocol"
	"github.com/newo-ether/filo/internal/uploads"
)

// The desktop IPC gateway is the service the original Codex desktop launches as
// one Windows service account. It owns no native history of its own: it forwards
// desktop sessions, and it reads the selected original account through the
// private user helper credential recorded next to it.
const (
	// systemServiceDirectoryRefusal rejects a directory that is missing or not
	// absolute, so a relative path can never resolve against a working directory
	// the service manager chose.
	systemServiceDirectoryRefusal = "Provide an absolute private Filo service directory"
	// systemServiceBindRefusal rejects a published or malformed bind/port pair.
	systemServiceBindRefusal = "Invalid Filo bind/port"
	// systemServiceSIDRefusal rejects a missing original desktop account SID.
	systemServiceSIDRefusal = "Missing or invalid Filo desktop account identity"
	// systemServiceCredentialRefusal rejects a helper credential path that is
	// missing or not absolute.
	systemServiceCredentialRefusal = "Invalid Filo helper credential path"
	// systemServiceDiagnosticPrefix leads the one startup failure line.
	systemServiceDiagnosticPrefix = "Filo system service failed: "
)

// systemServiceSIDPattern admits local/domain and cloud account SID families.
var systemServiceSIDPattern = regexp.MustCompile(`^S-1-(?:5-21|12-1)-[0-9-]+$`)

// systemServiceOptions configures one desktop IPC gateway entry point.
type systemServiceOptions struct {
	// listen defaults to net.Listen. Tests can verify the requested bind
	// address without exposing a gateway authenticated by a test key.
	listen func(string, string) (net.Listener, error)
	// Directory is the private service directory holding config.json and token.
	Directory string
	// Output receives the ready record. Nil selects standard output.
	Output io.Writer
	// Error receives the one startup failure line. Nil selects standard error.
	Error io.Writer
}

// RunSystemService runs the desktop IPC gateway entry point. It returns the
// process exit code: 0 after a requested shutdown, 1 when startup failed.
func RunSystemService(arguments []string, stderr io.Writer) int {
	var directory string
	if len(arguments) > 0 {
		directory = arguments[0]
	}
	return runSystemService(systemServiceOptions{Directory: directory, Error: stderr})
}

// runSystemService admits one gateway and reports its failure as one line.
func runSystemService(options systemServiceOptions) int {
	if err := serveSystemService(options); err != nil {
		writeEntryDiagnostic(options.Error, systemServiceDiagnosticPrefix, err.Error())
		return 1
	}
	return 0
}

// systemServiceReady is the one record a launcher reads from standard output.
type systemServiceReady struct {
	Service string    `json:"service"`
	Device  string    `json:"device"`
	Mode    string    `json:"mode"`
	Port    int       `json:"port"`
	Build   buildInfo `json:"build"`
}

// serveSystemService admits one desktop IPC gateway and blocks until it stops.
// Startup failures release every resource created before returning the error.
func serveSystemService(options systemServiceOptions) error {
	if options.Directory == "" || !filepath.IsAbs(options.Directory) {
		return errors.New(systemServiceDirectoryRefusal)
	}
	config, err := readEntryJSON(filepath.Join(options.Directory, entryConfigName))
	if err != nil {
		return err
	}
	bind, port, admitted := readEntryBinding(config)
	if !admitted {
		return errors.New(systemServiceBindRefusal)
	}
	ids, err := configuredSources(config)
	if err != nil {
		return err
	}
	desktopEnabled := hasConfiguredSource(ids, codexDesktopSource)
	sid, _ := config["desktopSid"].(string)
	if !validSourceAccount(sid) {
		return errors.New(systemServiceSIDRefusal)
	}
	token, err := readEntryText(filepath.Join(options.Directory, entryTokenName))
	if err != nil {
		return err
	}
	// The selected original account is resolved when a read needs it, and the
	// resolution is remembered until it succeeds.
	var historyWorker *UserWorker
	metadata := history.NewNativeHistory(nativeHome(sid), workerHistoryReader(&historyWorker))
	workerTokenPath, _ := config["workerTokenPath"].(string)
	if !filepath.IsAbs(workerTokenPath) {
		return errors.New(systemServiceCredentialRefusal)
	}
	workerURL, _ := config["workerUrl"].(string)
	_, workerPortText, _ := net.SplitHostPort(strings.TrimPrefix(workerURL, "http://"))
	workerPort, _ := strconv.Atoi(workerPortText)
	if err := validateSourceEndpoints(config, ids, workerPort); err != nil {
		return err
	}
	taskDirectory := ""
	if desktopEnabled {
		taskDirectory = filepath.Join(filepath.Dir(workerTokenPath), serviceTaskDirectoryName)
	}
	workerCredential := UserWorkerTokenFunc(func(context.Context) (string, error) { return readEntryText(workerTokenPath) })
	worker, err := NewUserWorker(workerURL, workerCredential, metadata, taskDirectory, DefaultUserWorkerTimeouts)
	historyWorker = worker
	if err != nil {
		return err
	}
	if stopProofs, err := startTerminalProofs(ids, sid); err == nil {
		defer stopProofs()
	} else {
		// Without verified presence the worker refuses inaccessible terminals.
		// A busy pipe must not take other native clients offline.
		writeEntryDiagnostic(options.Error, systemServiceDiagnosticPrefix, err.Error())
	}
	var attachments *uploads.Store
	if usesUploadStore(ids) {
		attachments, err = uploads.New(filepath.Join(filepath.Dir(workerTokenPath), "uploads"))
		if err != nil {
			worker.Close()
			return err
		}
		defer attachments.Close()
	}
	hub := NewHub()
	changes := &sourceChanges{}
	var desktopAdapter Adapter
	var legacy SessionAPI
	var usage func(context.Context) (protocol.AccountUsage, error)
	var status func() DesktopStatus
	if desktopEnabled {
		// The selected user's helper owns the desktop native transport now: it
		// joins the Codex Desktop shim endpoint when Desktop runs and keeps the
		// auxiliary app-server as its fallback. The gateway forwards this one
		// source and never dials a second native transport of its own.
		proxy := newUserSource(worker, codexDesktopSource, func(session string) {
			hub.Changed(session)
			changes.changed(codexDesktopSource, session)
		})
		worker.SetChangedHandler(func(id string) {
			hub.Changed(id)
			changes.changed(codexDesktopSource, id)
		})
		usage = worker.Usage
		legacy = proxy
		status = func() DesktopStatus {
			value := proxy.status(context.Background())
			return DesktopStatus{State: value.State, Error: value.Error}
		}
		desktopAdapter = sourceAdapter(codexDesktopSource, Adapter{
			Scope: proxy.scope, Sessions: &desktopUserSource{proxy}, StatusSource: proxy.status,
			CapabilitySource: proxy.capabilities, Usage: usage, Uploads: attachments,
			Capabilities: desktopSourceCapabilities(true)})
	}
	adapters := gatewaySourceAdapters(ids, worker, changes.changed, desktopAdapter, attachments)
	for _, id := range ids {
		if id == elevatedTerminalID {
			endpoints := &elevatedTerminals{dir: options.Directory, sid: sid, worker: worker}
			provider := &openCodeProvider{&terminalService{endpoints}}
			terminal := providerAdapterFor(id, provider, changes.changed)
			// Only existing, source-bound gateway uploads. Local paths and reads
			// through the system account remain unavailable.
			terminal.Uploads = attachments
			adapters = append(adapters, terminal)
		} else if sourceProfiles[id].systemOnly {
			adapters = append(adapters, providerAdapter(id, options.Directory, changes.changed))
		}
	}
	var httpServer *http.Server
	shutdown := func() {
		hub.Close()
		worker.Close()
		if httpServer != nil {
			closeContext, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = httpServer.Shutdown(closeContext)
			_ = httpServer.Close()
		}
	}
	latch := newExitLatch()
	server, err := NewPublicServer(ServerOptions{
		Sessions:      legacy,
		Adapters:      adapters,
		Uploads:       attachments,
		Usage:         usage,
		Token:         token,
		Events:        hub,
		OnShutdown:    func() { latch.stop(0, shutdown) },
		CreateLogPath: filepath.Join(options.Directory, createSystemLogName),
		DesktopStatus: status,
	})
	if err != nil {
		shutdown()
		return err
	}
	changes.set(server.Server)
	defer changes.set(nil)
	httpServer = &http.Server{Handler: server, ReadHeaderTimeout: entryHeaderTimeout, MaxHeaderBytes: 16 << 10}
	bind, enabled, err := gatewayTransport(config, bind)
	if err != nil {
		shutdown()
		return err
	}
	listen := options.listen
	if listen == nil {
		listen = net.Listen
	}
	listener, err := listen("tcp", net.JoinHostPort(bind, strconv.Itoa(port)))
	if err != nil {
		shutdown()
		return err
	}
	if enabled {
		defer serveTailcat(options.Directory, httpServer)()
	}
	go func() { _ = httpServer.Serve(listener) }()
	device, _ := os.Hostname()
	mode := "desktop-ipc"
	if !desktopEnabled {
		mode = "sources"
	}
	writeEntryRecord(options.Output, systemServiceReady{
		Service: "Filo",
		Device:  device,
		Mode:    mode,
		Port:    port,
		Build:   currentBuildInfo("gateway"),
	})
	signals, cancelSignals := entrySignals()
	defer cancelSignals()
	go func() {
		for range signals {
			latch.stop(0, shutdown)
		}
	}()
	<-latch.done
	return nil
}

// nativeHome resolves and caches one original account home. Failed resolutions
// are not cached so a subsequent read can try again.
func nativeHome(sid string) func(context.Context) (string, error) {
	var mu sync.Mutex
	var home string
	resolved := false
	return func(ctx context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if resolved {
			return home, nil
		}
		value, err := sourceHome(ctx, sid)
		if err != nil {
			return "", err
		}
		home, resolved = value, true
		return value, nil
	}
}
