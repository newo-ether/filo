package codexshim

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/codex"
)

// helperEnv makes the test binary re-exec itself as a fake native executable.
// The shim under test launches os.Executable() with this variable set, so the
// whole lifecycle runs against processes that never touch a real codex.exe.
const helperEnv = "FILO_SHIM_TEST_HELPER"

// helperArgsFileEnv points the helper at the file where it records argv.
const helperArgsFileEnv = "FILO_SHIM_TEST_HELPER_ARGS_FILE"

// Platform fixtures may attach a test-only descendant to the echo backend.
var fixtureBackend func()

func TestMain(m *testing.M) {
	if mode := os.Getenv(helperEnv); mode != "" {
		os.Exit(runHelper(mode))
	}
	os.Exit(m.Run())
}

func runHelper(mode string) int {
	name, tail, _ := strings.Cut(mode, ":")
	switch name {
	case "native-exit":
		return nativeExitHelper(tail)
	case "ws-echo":
		return wsEchoHelper()
	case "bridge-fail":
		return bridgeFailHelper()
	}
	fmt.Fprintln(os.Stderr, "unknown shim test helper mode")
	return 2
}

func recordHelperArgs() {
	file := os.Getenv(helperArgsFileEnv)
	if file == "" {
		return
	}
	_ = os.WriteFile(file, []byte(strings.Join(os.Args[1:], "\x00")), 0o600)
}

// nativeExitHelper impersonates the native executable: it records the argv it
// received and exits with the requested status.
func nativeExitHelper(codeText string) int {
	code := 0
	if codeText != "" {
		fmt.Sscanf(codeText, "%d", &code)
	}
	recordHelperArgs()
	return code
}

// bridgeFailHelper impersonates a native child that never becomes ready: when
// invoked as a bridged child (the shim's own --ws-auth flag is present) it
// blocks without listening, and when invoked as a plain passthrough it records
// its argv and exits with code 5. This exercises the shim's fail-open retry.
func bridgeFailHelper() int {
	for _, argument := range os.Args[1:] {
		if argument == "--ws-auth" {
			time.Sleep(10 * time.Minute)
			return 3
		}
	}
	recordHelperArgs()
	return 5
}

// wsEchoHelper impersonates the native app-server on the loopback endpoint the
// shim reserved. It requires the bearer credential the shim published, answers
// the initialize handshake with a usable result, consumes the initialized
// notification and echoes diagnostic messages with an "echo:" prefix.
func wsEchoHelper() int {
	if fixtureBackend != nil {
		fixtureBackend()
	}
	recordHelperArgs()
	listen, tokenPath := "", ""
	args := os.Args[1:]
	for index := 0; index < len(args); index++ {
		switch args[index] {
		case "--listen":
			if index+1 < len(args) {
				listen = args[index+1]
				index++
			}
		case "--ws-token-file":
			if index+1 < len(args) {
				tokenPath = args[index+1]
				index++
			}
		}
	}
	if listen == "" || tokenPath == "" {
		fmt.Fprintln(os.Stderr, "ws-echo helper needs --listen and --ws-token-file")
		return 2
	}
	credential, err := os.ReadFile(tokenPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ws-echo helper cannot read the token file")
		return 2
	}
	expected := "Bearer " + strings.TrimSpace(string(credential))
	_, address, found := strings.Cut(listen, "://")
	if !found {
		fmt.Fprintln(os.Stderr, "ws-echo helper got a malformed listen endpoint")
		return 2
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ws-echo helper cannot bind the endpoint")
		return 2
	}
	server := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != expected {
			http.Error(writer, "unauthorized", http.StatusUnauthorized)
			return
		}
		socket, upgradeErr := codex.UpgradeWebSocket(writer, request)
		if upgradeErr != nil {
			return
		}
		go serveEchoSocket(socket)
	})}
	err = server.Serve(listener)
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(os.Stderr, "ws-echo helper server failed")
		return 2
	}
	return 0
}

func serveEchoSocket(socket *codex.WebSocket) {
	defer socket.Terminate()
	for {
		message, err := socket.ReadMessage()
		if err != nil {
			return
		}
		if string(message) == `{"method":"close-test-socket"}` {
			return // Drop just this client, keeping the server alive.
		}
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		var response []byte
		if json.Unmarshal(message, &request) == nil && request.Method == "initialize" && len(request.ID) > 0 {
			home := os.Getenv("CODEX_HOME")
			if home == "" {
				home = "test-home"
			}
			response, _ = json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      request.ID,
				"result":  map[string]any{"codexHome": home, "userAgent": "filo-codex-shim-test"},
			})
		} else if request.Method == "initialized" && len(request.ID) == 0 {
			// JSON-RPC notifications have no response. An echo here races host
			// admission and is not a valid JSON-RPC envelope.
			continue
		} else {
			response = append([]byte("echo:"), message...)
		}
		if socket.WriteText(response) != nil {
			return
		}
	}
}

func testHelperBinary(t *testing.T) string {
	t.Helper()
	helper, err := os.Executable()
	if err != nil {
		t.Skipf("cannot resolve the test binary: %v", err)
	}
	return helper
}

func TestRunAppServerBridge(t *testing.T) {
	helper := testHelperBinary(t)
	directory := filepath.Join(t.TempDir(), "Filo")
	runtimePath := filepath.Join(directory, RuntimeFileName)
	argsFile := filepath.Join(directory, "child-args.txt")
	tokenPath := filepath.Join(directory, TokenFileName)
	stdinReader, stdinWriter := io.Pipe()
	stdoutReader, stdoutWriter := io.Pipe()
	lines := make(chan string, 64)
	go func() {
		scanner := bufio.NewScanner(stdoutReader)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	done := make(chan int, 1)
	go func() {
		done <- Run(Options{
			Args: []string{"app-server", "--listen", "ws://127.0.0.1:1", "--stdio",
				"--ws-auth", "capability-token", "--ws-token-file", "stale", "--custom", "value"},
			Environ:      []string{helperEnv + "=ws-echo", helperArgsFileEnv + "=" + argsFile},
			ResolveReal:  func() (string, error) { return helper, nil },
			RuntimePath:  runtimePath,
			Stdin:        stdinReader,
			Stdout:       stdoutWriter,
			Stderr:       io.Discard,
			ReadyTimeout: 30 * time.Second,
		})
	}()

	var record RuntimeRecord
	var discoverErr error
	deadline := time.Now().Add(20 * time.Second)
	for {
		record, discoverErr = Discover(runtimePath)
		if discoverErr == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("runtime record never published: %v", discoverErr)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if record.PID != os.Getpid() {
		t.Errorf("record PID = %d, want %d", record.PID, os.Getpid())
	}
	if record.CodexPath != helper {
		t.Errorf("record CodexPath = %q, want %q", record.CodexPath, helper)
	}
	if !tokenPattern.MatchString(record.Token) {
		t.Errorf("record token %q is not a 64-hex credential", record.Token)
	}
	if record.Port < 1 || record.Port > 65535 {
		t.Errorf("record port = %d", record.Port)
	}
	if _, err := time.Parse(time.RFC3339, record.StartedAt); err != nil {
		t.Errorf("record StartedAt %q does not parse: %v", record.StartedAt, err)
	}

	fmt.Fprintln(stdinWriter, `{"method":"ping"}`)
	select {
	case line := <-lines:
		if line != `echo:{"method":"ping"}` {
			t.Fatalf("bridged echo = %q", line)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("no echoed message came back through the bridge")
	}

	// The child must have received the shim's own transport flags, with the
	// Desktop-supplied ones filtered out and the unrelated ones preserved.
	childArgs, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("cannot read the child argv record: %v", err)
	}
	joined := strings.Join(strings.Split(string(childArgs), "\x00"), " ")
	if !strings.Contains(joined, fmt.Sprintf("--listen ws://127.0.0.1:%d", record.Port)) {
		t.Errorf("child argv lacks the shim endpoint: %q", joined)
	}
	if strings.Contains(joined, "ws://127.0.0.1:1") || strings.Contains(joined, "--stdio") ||
		strings.Contains(joined, "stale") {
		t.Errorf("child argv kept a Desktop transport flag: %q", joined)
	}
	if !strings.Contains(joined, "--custom value") {
		t.Errorf("child argv dropped an unrelated flag: %q", joined)
	}

	// A second client joins through the published record and completes the
	// authenticated initialize handshake, exactly as Filo will.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	rendezvous, err := Join(ctx, runtimePath, 15*time.Second)
	if err != nil {
		t.Fatalf("second client cannot join the shim endpoint: %v", err)
	}
	rendezvous.Host.Close()

	stdinWriter.Close()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("shim exit code = %d, want 0", code)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("shim never returned after Desktop closed stdin")
	}
	if _, err := Discover(runtimePath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("runtime record survived the shim exit: %v", err)
	}
	if _, err := os.Stat(tokenPath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("token file survived the shim exit: %v", err)
	}
}

// TestRunBridgesAppServerBehindGlobalFlags covers the Desktop invocation
// shape: global -c overrides precede the app-server subcommand. The old
// Args[0] check sent these through passthrough, so the shim never bridged.
func TestRunBridgesAppServerBehindGlobalFlags(t *testing.T) {
	helper := testHelperBinary(t)
	directory := filepath.Join(t.TempDir(), "Filo")
	runtimePath := filepath.Join(directory, RuntimeFileName)
	argsFile := filepath.Join(directory, "child-args.txt")
	stdinReader, stdinWriter := io.Pipe()
	stdoutReader, stdoutWriter := io.Pipe()
	lines := make(chan string, 8)
	go func() {
		scanner := bufio.NewScanner(stdoutReader)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	done := make(chan int, 1)
	go func() {
		done <- Run(Options{
			Args: []string{"-c", "features.code_mode_host=true", "app-server",
				"--analytics-default-enabled"},
			Environ:      []string{helperEnv + "=ws-echo", helperArgsFileEnv + "=" + argsFile},
			ResolveReal:  func() (string, error) { return helper, nil },
			RuntimePath:  runtimePath,
			Stdin:        stdinReader,
			Stdout:       stdoutWriter,
			Stderr:       io.Discard,
			ReadyTimeout: 30 * time.Second,
		})
	}()
	var record RuntimeRecord
	var discoverErr error
	deadline := time.Now().Add(20 * time.Second)
	for {
		record, discoverErr = Discover(runtimePath)
		if discoverErr == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("runtime record never published: %v", discoverErr)
		}
		time.Sleep(100 * time.Millisecond)
	}
	fmt.Fprintln(stdinWriter, `{"method":"ping"}`)
	select {
	case line := <-lines:
		if line != `echo:{"method":"ping"}` {
			t.Fatalf("bridged echo = %q", line)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("no echoed message came back through the bridge")
	}
	childArgs, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("cannot read the child argv record: %v", err)
	}
	joined := strings.Join(strings.Split(string(childArgs), "\x00"), " ")
	if !strings.Contains(joined, "-c features.code_mode_host=true app-server") {
		t.Errorf("child argv lost the global flags before app-server: %q", joined)
	}
	if !strings.Contains(joined, fmt.Sprintf("--listen ws://127.0.0.1:%d", record.Port)) {
		t.Errorf("child argv lacks the shim endpoint: %q", joined)
	}
	stdinWriter.Close()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("shim exit code = %d, want 0", code)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("shim never returned after Desktop closed stdin")
	}
}

func TestRunPassthroughForwardsArgumentsAndExitCode(t *testing.T) {
	helper := testHelperBinary(t)
	cases := [][]string{
		{"app-server"},
		{"app-server", "--listen", "stdio://"},
		{"app-server", "--listen", "ws://127.0.0.1:1234"},
		{"app-server", "help"},
		{"app-server", "daemon", "--verbose"},
		{"exec", "hi"},
		{"--version"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			argsFile := filepath.Join(t.TempDir(), "args.txt")
			code := Run(Options{
				Args: args,
				Environ: []string{helperEnv + "=native-exit:7",
					helperArgsFileEnv + "=" + argsFile},
				ResolveReal: func() (string, error) { return helper, nil },
				RuntimePath: filepath.Join(t.TempDir(), RuntimeFileName),
				Stdin:       strings.NewReader(""),
				Stdout:      io.Discard,
				Stderr:      io.Discard,
			})
			if code != 7 {
				t.Fatalf("exit code = %d, want 7", code)
			}
			content, err := os.ReadFile(argsFile)
			if err != nil {
				t.Fatalf("helper never recorded its argv: %v", err)
			}
			if string(content) != strings.Join(args, "\x00") {
				t.Errorf("forwarded argv = %q, want %q", content, strings.Join(args, "\x00"))
			}
		})
	}
}

func TestRunReportsNativeExitBeforeEndpoint(t *testing.T) {
	helper := testHelperBinary(t)
	directory := filepath.Join(t.TempDir(), "Filo")
	runtimePath := filepath.Join(directory, RuntimeFileName)
	code := Run(Options{
		Args:         []string{"app-server", "--analytics-default-enabled"},
		Environ:      []string{helperEnv + "=native-exit:3"},
		ResolveReal:  func() (string, error) { return helper, nil },
		RuntimePath:  runtimePath,
		Stdin:        strings.NewReader(""),
		Stdout:       io.Discard,
		Stderr:       io.Discard,
		ReadyTimeout: 5 * time.Second,
	})
	if code != 3 {
		t.Fatalf("exit code = %d, want the native exit code 3", code)
	}
	if _, err := Discover(runtimePath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("runtime record survived a failed startup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(directory, TokenFileName)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("token file survived a failed startup: %v", err)
	}
}

// TestRunFallsBackToPassthroughWhenBridgeCannotStart verifies the fail-open
// contract: a bridge that never reaches its readiness budget must not fail
// Desktop's startup. The shim cleans up its artifacts, kills the stuck child,
// and re-runs the invocation verbatim against the native executable, reporting
// the native exit code.
func TestRunFallsBackToPassthroughWhenBridgeCannotStart(t *testing.T) {
	helper := testHelperBinary(t)
	directory := filepath.Join(t.TempDir(), "Filo")
	runtimePath := filepath.Join(directory, RuntimeFileName)
	argsFile := filepath.Join(directory, "child-args.txt")
	desktopArgs := []string{"app-server", "--stdio", "--custom", "value"}
	code := Run(Options{
		Args: desktopArgs,
		Environ: []string{
			helperEnv + "=bridge-fail",
			helperArgsFileEnv + "=" + argsFile,
		},
		ResolveReal:  func() (string, error) { return helper, nil },
		RuntimePath:  runtimePath,
		Stdin:        strings.NewReader(""),
		Stdout:       io.Discard,
		Stderr:       io.Discard,
		ReadyTimeout: 2 * time.Second,
	})
	if code != 5 {
		t.Fatalf("exit code = %d, want the passthrough's native exit code 5", code)
	}
	content, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("fallback never recorded its argv: %v", err)
	}
	if string(content) != strings.Join(desktopArgs, "\x00") {
		t.Errorf("fallback argv = %q, want the Desktop invocation verbatim %q",
			content, strings.Join(desktopArgs, "\x00"))
	}
	if _, err := Discover(runtimePath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("runtime record survived a failed bridge: %v", err)
	}
	if _, err := os.Stat(filepath.Join(directory, TokenFileName)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("token file survived a failed bridge: %v", err)
	}
}
