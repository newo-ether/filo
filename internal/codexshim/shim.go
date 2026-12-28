package codexshim

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/newo-ether/filo/internal/codex"
)

const (
	// defaultReadyTimeout bounds the wait for the native child's endpoint.
	defaultReadyTimeout = 30 * time.Second
	// dialAttemptTimeout bounds one readiness dial.
	dialAttemptTimeout = 2 * time.Second
	// readinessPoll separates readiness dials.
	readinessPoll = 200 * time.Millisecond
	// shimDiagnosticPrefix leads every shim diagnostic line.
	shimDiagnosticPrefix = "filo-codex-shim: "
)

// Options configures one Run. Zero values select the documented defaults, and
// every dependency is replaceable so the lifecycle can be exercised in tests.
type Options struct {
	// Args are the arguments Codex Desktop passed, without the executable.
	Args []string
	// Environ is the environment the shim received.
	Environ []string
	// Stdin, Stdout and Stderr are the Desktop-facing transport. Nil selects
	// the process streams.
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// ResolveReal overrides native executable discovery. Nil selects
	// ResolveRealCodex over Environ.
	ResolveReal func() (string, error)
	// RuntimePath overrides the published rendezvous path. Nil selects
	// DefaultRuntimePath.
	RuntimePath string
	// ReadyTimeout bounds the native readiness wait. Zero selects 30 seconds.
	ReadyTimeout time.Duration

	// Set only for a verified Desktop owner. A nil channel disables the case.
	ownerDone <-chan struct{}
}

// Run executes one shim invocation and returns its exit code. Non-app-server
// invocations are forwarded verbatim; the app-server invocation becomes the
// Desktop-facing stdio end of the shim bridge.
func Run(options Options) int {
	logDiagnostic("run pid=%d argc=%d", os.Getpid(), len(options.Args))
	done, stop := watchDesktop()
	defer stop()
	options.ownerDone = done
	code := run(options)
	logDiagnostic("exit pid=%d code=%d", os.Getpid(), code)
	return code
}

func run(options Options) int {
	if options.Stdin == nil {
		options.Stdin = os.Stdin
	}
	if options.Stdout == nil {
		options.Stdout = os.Stdout
	}
	if options.Stderr == nil {
		options.Stderr = os.Stderr
	}
	// Desktop places global flags (for example -c key=value) before the
	// app-server subcommand, so the subcommand is not necessarily Args[0].
	index := appServerIndex(options.Args)
	if index < 0 || nativeSubcommand(options.Args, index) || startupModeInvocation(options.Args) ||
		!desktopBridgeInvocation(options.Args, index) {
		return runPassthrough(options)
	}
	return runAppServer(options, index)
}

// startupModeInvocation reports whether Desktop asked for one of the native
// startup-configuration modes: the pre-policy read with browser OAuth
// recovery (--startup-oauth), the sign-out recovery flow
// (--startup-sign-out), or the validate-and-print mode
// (--print-startup-config). These runs never serve a session: the native
// executable answers a fixed allowlist of methods over the same stdio and
// then exits. Filtering the mode flag away and bridging instead would leave
// Desktop's early configRequirements/read unanswered with "Not initialized",
// which 26.1201 treats as a fatal startup policy failure, so these
// invocations must reach the native executable verbatim.
func startupModeInvocation(args []string) bool {
	for _, argument := range args {
		switch argument {
		case "--print-startup-config", "--startup-oauth", "--startup-sign-out", "--startup-client-info":
			return true
		}
	}
	return false
}

// The CLI override is inherited by helper processes too. A plain
// app-server probe or a caller providing its own listener must run natively,
// without publishing over Desktop or deleting its record on exit.
func desktopBridgeInvocation(args []string, index int) bool {
	for _, arg := range args[index+1:] {
		if arg == "--analytics-default-enabled" || arg == "--stdio" {
			return true
		}
	}
	return false
}

// appServerIndex returns the position of the app-server subcommand token, or
// -1 when the invocation is not an app-server one.
func appServerIndex(args []string) int {
	for position, argument := range args {
		if strings.EqualFold(argument, "app-server") {
			return position
		}
	}
	return -1
}

// nativeSubcommand reports the token following the app-server subcommand when
// it is a native subcommand that must reach the real executable untouched.
func nativeSubcommand(args []string, index int) bool {
	if index+1 >= len(args) {
		return false
	}
	switch args[index+1] {
	case "daemon", "proxy", "generate-ts", "generate-json-schema", "help":
		return true
	}
	return false
}

// runPassthrough forwards one non-bridged invocation with shared streams and
// the native exit code.
func runPassthrough(options Options) int {
	real := resolveReal(options)
	if real == "" {
		return 1
	}
	return runPassthroughWith(options, real)
}

// runPassthroughWith forwards one invocation to an already resolved native
// executable with shared streams and the native exit code.
func runPassthroughWith(options Options, real string) int {
	logDiagnostic("passthrough native=%s", real)
	command := exec.Command(real, options.Args...)
	command.Stdin, command.Stdout, command.Stderr = options.Stdin, options.Stdout, options.Stderr
	// The same recursion guard applies here: a forwarded subcommand must never
	// see CODEX_CLI_PATH pointing back at the shim.
	command.Env = childEnvironment(options.Environ)
	if options.ownerDone != nil {
		select {
		case <-options.ownerDone:
			return 0
		default:
		}
		child, err := startOwned(command)
		if err != nil {
			// Preserve native stdio if a restrictive outer job forbids nesting.
			logDiagnostic("passthrough job unavailable: %v", err)
			child, err = startPlain(command)
		}
		if err != nil {
			return 1
		}
		defer child.release()
		select {
		case <-options.ownerDone:
			child.stop()
			return 0
		case <-child.done:
			return child.code
		}
	}
	code := exitCodeOf(command.Run())
	logDiagnostic("passthrough exit code=%d", code)
	return code
}

func resolveReal(options Options) string {
	resolve := options.ResolveReal
	if resolve == nil {
		found, err := ResolveRealCodex(options.Environ)
		if err != nil {
			reportDiag(options.Stderr, "%s", err.Error())
			return ""
		}
		return found
	}
	real, err := resolve()
	if err != nil {
		reportDiag(options.Stderr, "%s", err.Error())
		return ""
	}
	if real == "" {
		reportDiag(options.Stderr, "no native Codex executable is available")
		return ""
	}
	return real
}

// runAppServer starts the native app-server on a loopback WebSocket endpoint,
// publishes the rendezvous, and bridges Desktop's stdio to it. index is the
// position of the app-server token inside the Desktop-supplied arguments; any
// tokens before it are global flags and travel to the native child unchanged.
// The bridge is the Filo sharing path and strictly optional: whenever it
// cannot be established, the invocation falls back to a verbatim native
// passthrough so Desktop always receives its ordinary app-server and a
// Filo-side failure can never break it.
func runAppServer(options Options, index int) int {
	real := resolveReal(options)
	if real == "" {
		return 1
	}
	code, bridged := bridgeAppServer(options, index, real)
	if bridged {
		return code
	}
	logDiagnostic("fallbackToPassthrough native=%s", real)
	return runPassthroughWith(options, real)
}

// bridgeAppServer runs the shared-server bridge and reports whether it took
// over. bridged is false when the invocation still has to fall back to a
// verbatim native passthrough; every failure path cleans up its own runtime
// artifacts before returning.
func bridgeAppServer(options Options, index int, real string) (int, bool) {
	logDiagnostic("native=%s", real)
	runtimePath := options.RuntimePath
	if runtimePath == "" {
		value, err := DefaultRuntimePath()
		if err != nil {
			reportDiag(options.Stderr, "%s", err.Error())
			return 1, false
		}
		runtimePath = value
	}
	logDiagnostic("runtimePath=%s", runtimePath)
	directory := filepath.Dir(runtimePath)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		reportDiag(options.Stderr, "cannot create the runtime directory")
		return 1, false
	}
	// Keep the record and token paired for the entire lifetime of this bridge.
	// Other invocations retain their ordinary native stdio path.
	release, err := claimPublication(runtimePath)
	if err != nil {
		logDiagnostic("shared runtime publication unavailable")
		return 1, false
	}
	defer release()
	port, err := ReservePort()
	if err != nil {
		reportDiag(options.Stderr, "cannot allocate a loopback port")
		return 1, false
	}
	token, err := newToken()
	if err != nil {
		reportDiag(options.Stderr, "cannot create the native credential")
		return 1, false
	}
	tokenPath := filepath.Join(directory, TokenFileName)
	if err := writePrivate(tokenPath, []byte(token)); err != nil {
		reportDiag(options.Stderr, "cannot publish the native credential")
		return 1, false
	}
	endpoint := fmt.Sprintf("ws://127.0.0.1:%d", port)
	arguments := make([]string, 0, len(options.Args)+6)
	arguments = append(arguments, options.Args[:index]...)
	arguments = append(arguments, "app-server")
	arguments = append(arguments, FilterDesktopArguments(options.Args[index+1:])...)
	arguments = append(arguments, "--listen", endpoint, "--ws-auth", "capability-token",
		"--ws-token-file", tokenPath)
	command := exec.Command(real, arguments...)
	command.Env = childEnvironment(options.Environ)
	logDiagnostic("childArgc=%d", len(arguments))
	// The protocol lives on the WebSocket; native stdout diagnostics must never
	// contaminate the JSONL stream Desktop reads.
	command.Stdout = io.Discard
	command.Stderr = options.Stderr
	child, err := startOwned(command)
	if err != nil {
		_ = os.Remove(tokenPath)
		reportDiag(options.Stderr, "cannot start the native app server: %v", err)
		return 1, false
	}
	defer child.release()
	logDiagnostic("childPid=%d endpoint=%s", child.pid, endpoint)
	return bridgeStdio(options, child,
		runtimePath, tokenPath, endpoint, token, real)
}

// bridgeStdio runs the three-way lifecycle: Desktop stdio, the shim's own
// WebSocket client, and the native child. It reports the exit code the shim
// must give Desktop plus whether the bridge took over; once the endpoint is
// ready the bridge owns the run and never falls back.
func bridgeStdio(options Options, child *nativeChild,
	runtimePath, tokenPath, endpoint, token, real string) (int, bool) {
	defer func() {
		_ = RemoveRuntime(runtimePath)
		_ = os.Remove(tokenPath)
	}()
	socket, ready := awaitEndpoint(options, child.done, endpoint, token)
	if !ready {
		child.stop()
		select {
		case <-options.ownerDone:
			return 0, true // Never respawn into passthrough after Desktop quit.
		default:
			return child.code, false
		}
	}
	record := RuntimeRecord{Port: recordPort(endpoint), Token: token, PID: os.Getpid(),
		CodexPath: real, StartedAt: time.Now().UTC().Format(time.RFC3339)}
	if err := WriteRuntime(runtimePath, record); err != nil {
		// The bridge still serves Desktop; Filo simply will not see this run.
		reportDiag(options.Stderr, "cannot publish the runtime record: %v", err)
	} else {
		logDiagnostic("recordPublished path=%s", runtimePath)
	}
	stdinEOF := make(chan struct{})
	go pumpStdin(&tapReader{inner: options.Stdin}, socket, stdinEOF)
	serverEOF := make(chan struct{})
	go pumpServer(&tapWriter{inner: options.Stdout}, socket, serverEOF)
	select {
	case <-child.done:
		socket.Terminate()
		logDiagnostic("bridgeEnd=childExited code=%d", child.code)
		return child.code, true
	case <-options.ownerDone:
		logDiagnostic("bridgeEnd=desktopExited")
	case <-stdinEOF:
		logDiagnostic("bridgeEnd=desktopStdioEOF")
	case <-serverEOF:
		// A broken Desktop stdout or a disconnected client does not imply
		// that the multi-client WebSocket server will exit on its own.
		select {
		case <-child.done:
			socket.Terminate()
			return child.code, true
		case <-options.ownerDone:
		case <-stdinEOF:
		case <-time.After(time.Second):
		}
		logDiagnostic("bridgeEnd=transportClosed")
	}
	child.stop()
	socket.Terminate()
	return 0, true
}

// Only the launching shim owns these resources. Read code after done closes.
type nativeChild struct {
	pid     int
	done    chan struct{}
	code    int
	kill    func()
	release func()
}

func (c *nativeChild) stop() {
	select {
	case <-c.done:
	default:
		c.kill()
		<-c.done
	}
}

func startPlain(cmd *exec.Cmd) (*nativeChild, error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := &nativeChild{pid: cmd.Process.Pid, done: make(chan struct{}),
		kill: func() { _ = cmd.Process.Kill() }, release: func() {}}
	go func() {
		c.code = exitCodeOf(cmd.Wait())
		close(c.done)
	}()
	return c, nil
}

func exitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code := exit.ExitCode()
		if code >= 0 && code <= 255 {
			return code
		}
	}
	return 1
}

// awaitEndpoint dials the native endpoint until it accepts, the child exits,
// or the readiness budget elapses.
func awaitEndpoint(options Options, exited <-chan struct{}, endpoint, token string) (*codex.WebSocket, bool) {
	timeout := options.ReadyTimeout
	if timeout <= 0 {
		timeout = defaultReadyTimeout
	}
	deadline := time.Now().Add(timeout)
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+token)
	attempts := 0
	for time.Now().Before(deadline) {
		attempts++
		ctx, cancel := context.WithTimeout(context.Background(), dialAttemptTimeout)
		socket, err := codex.DialWebSocket(ctx, endpoint, headers, dialAttemptTimeout)
		cancel()
		if err == nil {
			logDiagnostic("endpointReady attempts=%d", attempts)
			return socket, true
		}
		select {
		case <-exited:
			logDiagnostic("endpointWaitFailed=childExited attempts=%d", attempts)
			return nil, false
		case <-options.ownerDone:
			return nil, false
		case <-time.After(readinessPoll):
		}
	}
	logDiagnostic("endpointWaitFailed=timeout attempts=%d", attempts)
	return nil, false
}

// pumpStdin forwards every Desktop line as one WebSocket text message. The
// first read failure or EOF ends the bridge direction and signals shutdown.
func pumpStdin(stdin io.Reader, socket *codex.WebSocket, stdinEOF chan struct{}) {
	defer close(stdinEOF)
	reader := bufio.NewReaderSize(stdin, 64*1024)
	for {
		line, err := reader.ReadString('\n')
		trimmed := strings.TrimRight(line, "\r\n")
		if trimmed != "" {
			if writeErr := socket.WriteText([]byte(trimmed)); writeErr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// pumpServer forwards every native message as one stdout line.
func pumpServer(stdout io.Writer, socket *codex.WebSocket, serverEOF chan struct{}) {
	defer close(serverEOF)
	buffer := make([]byte, 0, 16*1024)
	for {
		message, err := socket.ReadMessage()
		if err != nil {
			return
		}
		buffer = append(buffer[:0], message...)
		buffer = append(buffer, '\n')
		if _, writeErr := stdout.Write(buffer); writeErr != nil {
			return
		}
	}
}

// strippedArguments are the transport, credential, and startup-protocol flags
// the shim owns. Everything else Desktop passes survives untouched. Startup
// mode invocations never reach this filter (they route to passthrough in
// run); the entries remain so a stray startup flag can never leak into a
// bridged child, where --startup-oauth conflicts with --listen and the
// startup allowlist would otherwise swallow Desktop's session requests.
var strippedArguments = map[string]bool{
	"--listen":                    true,
	"--stdio":                     true,
	"--ws-auth":                   true,
	"--ws-token-file":             true,
	"--ws-token-sha256":           true,
	"--ws-shared-secret-file":     true,
	"--ws-issuer":                 true,
	"--ws-audience":               true,
	"--ws-max-clock-skew-seconds": true,
	"--startup-oauth":             true,
	"--startup-sign-out":          true,
	"--startup-client-info":       true,
}

// valueArguments take a separate value token that must be skipped with the flag.
var valueArguments = map[string]bool{
	"--listen":                    true,
	"--ws-auth":                   true,
	"--ws-token-file":             true,
	"--ws-token-sha256":           true,
	"--ws-shared-secret-file":     true,
	"--ws-issuer":                 true,
	"--ws-audience":               true,
	"--ws-max-clock-skew-seconds": true,
	"--startup-client-info":       true,
}

// FilterDesktopArguments removes the shim-owned transport flags from the
// arguments Desktop supplied, keeping every other flag and value verbatim.
func FilterDesktopArguments(args []string) []string {
	kept := make([]string, 0, len(args))
	for index := 0; index < len(args); index++ {
		argument := args[index]
		name, _, inline := strings.Cut(argument, "=")
		if !strippedArguments[name] {
			kept = append(kept, argument)
			continue
		}
		if !inline && valueArguments[name] {
			index++
		}
	}
	return kept
}

// childEnvironment removes the variables that would either recurse the shim
// (CODEX_CLI_PATH and the Desktop runtime CLI path it also points at the shim),
// or re-enter the MSIX sandbox path the override deliberately left behind.
func childEnvironment(environ []string) []string {
	kept := make([]string, 0, len(environ))
	for _, entry := range environ {
		key, _, _ := strings.Cut(entry, "=")
		upper := strings.ToUpper(key)
		if upper == "CODEX_CLI_PATH" || upper == "CODEX_APP_RUNTIME_CLI_PATH" ||
			upper == "CODEX_WINDOWS_SANDBOX_PACKAGE_FAMILY" ||
			upper == "CODEX_WINDOWS_SANDBOX_PROXY_PORTS" || strings.HasPrefix(upper, "CODEX_APP_SERVER_") {
			continue
		}
		kept = append(kept, entry)
	}
	return kept
}

func newToken() (string, error) {
	var material [32]byte
	if _, err := rand.Read(material[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(material[:]), nil
}

func recordPort(endpoint string) int {
	var port int
	if _, err := fmt.Sscanf(endpoint, "ws://127.0.0.1:%d", &port); err != nil {
		return 0
	}
	return port
}
