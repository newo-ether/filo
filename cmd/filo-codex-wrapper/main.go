// Command filo-codex-wrapper keeps one codex entry safe for elevated
// terminals. An elevated Codex TUI cannot discover its daemon through the
// AF_UNIX control socket, so the wrapper adds an explicit --remote endpoint
// naming the Filo WebSocket pump, which relays that connection to the very
// same socket a non-elevated TUI would have used. Every other invocation, and
// every internal failure, passes the original arguments to the real Codex
// untouched: the wrapper must never make codex unusable.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/newo-ether/filo/internal/codex"
	"github.com/newo-ether/filo/internal/service"
)

const (
	// codexRemoteTokenEnv names the variable the wrapper fills with the pump
	// token. The native TUI reads --remote-auth-token-env by that name.
	codexRemoteTokenEnv = "FILO_CODEX_REMOTE_TOKEN"
	// codexWrapperProbeBudget bounds the loopback reachability probe.
	codexWrapperProbeBudget = 750 * time.Millisecond
)

// injectionDecision is what the wrapper does with one invocation. Passthrough
// keeps Args and leaves Env empty.
type injectionDecision struct {
	Inject bool
	Args   []string
	// Env is the one environment variable to add, as name and value.
	Env [2]string
}

func main() {
	elevated, _ := currentElevated()
	endpoint, _ := service.ReadCodexWSEndpoint()
	decision := planInjection(os.Args[1:], elevated, endpoint, probeDaemon)
	if decision.Inject {
		// Without --cd the remote daemon uses its own data directory.
		// Keep explicit workspace flags and the user's launch directory.
		cwd, err := os.Getwd()
		if err != nil || !filepath.IsAbs(cwd) {
			decision = injectionDecision{Args: os.Args[1:]}
		} else {
			decision.Args = service.CodexRemoteWorkspace(cwd, decision.Args)
		}
	}
	path, err := realCodexPath()
	if err != nil {
		fmt.Fprintln(os.Stderr, "filo-codex-wrapper:", err)
		os.Exit(1)
	}
	// Only record candidates for the local daemon. An embedded or explicit
	// remote TUI must never keep a different loaded thread online.
	args := os.Args[1:]
	record := subcommandIsTUI(args) && !userControlsRemote(args) && !asksForHelpOrVersion(args) && (!elevated || decision.Inject)
	os.Exit(execute(path, decision.Args, decision.Env, record))
}

// planInjection is the whole policy, kept pure so tests can drive every
// branch without a console, a token or a daemon.
func planInjection(args []string, elevated bool, endpoint service.CodexWSEndpoint, reachable func(service.CodexWSEndpoint) bool) injectionDecision {
	pass := injectionDecision{Args: args}
	if !elevated || !codexWSEndpointUsable(endpoint) {
		return pass
	}
	if userControlsRemote(args) || asksForHelpOrVersion(args) || !subcommandIsTUI(args) {
		return pass
	}
	if !reachable(endpoint) {
		return pass
	}
	injected := make([]string, 0, len(args)+4)
	injected = append(injected, "--remote", "ws://127.0.0.1:"+strconv.Itoa(endpoint.Port)+"/",
		"--remote-auth-token-env", codexRemoteTokenEnv)
	injected = append(injected, args...)
	return injectionDecision{Inject: true, Args: injected, Env: [2]string{codexRemoteTokenEnv, endpoint.Token}}
}

// codexWSEndpointUsable is a last gate on top of the reader's validation.
func codexWSEndpointUsable(endpoint service.CodexWSEndpoint) bool {
	return endpoint.Version == 1 && endpoint.Port > 0 && endpoint.Port <= 65535 && endpoint.Token != ""
}

// userControlsRemote reports whether the caller already named a remote, a
// token source or disabled the daemon; injection would conflict or override.
func userControlsRemote(args []string) bool {
	for _, arg := range args {
		if arg == "--" {
			break
		}
		name := arg
		if index := strings.Index(arg, "="); index >= 0 {
			name = arg[:index]
		}
		switch name {
		case "--remote", "--remote-auth-token-env", "--no-daemon":
			return true
		}
	}
	return false
}

// asksForHelpOrVersion reports whether the invocation only prints version or
// help; those paths must never grow a remote endpoint.
func asksForHelpOrVersion(args []string) bool {
	for _, arg := range args {
		switch arg {
		case "--":
			return false
		case "--version", "-V", "--help", "-h":
			return true
		}
	}
	return false
}

// Codex accepts a positional initial prompt. Use the same exclusion list
// as terminal discovery, including commands with positional option values.
func subcommandIsTUI(args []string) bool {
	return service.InteractiveCodexArgs(args)
}

// An SSH logon may be unable to traverse the standalone installer's
// "current" junction. Resolve its explicit local package marker before PATH,
// which can still point at an older release. Never interpret it as a path.
var packageVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-(?:alpha|beta|rc)\.[0-9]+)?-(?:x86_64|aarch64)-pc-windows-msvc$`)

func standaloneBinary(root string) string {
	current := filepath.Join(root, "current", "bin", "codex.exe")
	if codexWrapperExists(current) {
		return current
	}
	f, err := os.Open(filepath.Join(root, "auto-update-version"))
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 129))
	version := strings.TrimSpace(string(b))
	if err != nil || len(b) > 128 || !packageVersion.MatchString(version) {
		return ""
	}
	path := filepath.Join(root, "releases", version, "bin", "codex.exe")
	if codexWrapperExists(path) {
		return path
	}
	return ""
}

// realCodexPath resolves the real Codex executable: the standalone package
// the user installed, with a PATH scan as fallback. The scan skips this
// wrapper's own file, so the wrapper never launches itself.
func realCodexPath() (string, error) {
	if home, err := os.UserHomeDir(); err == nil {
		if candidate := standaloneBinary(filepath.Join(home, ".codex", "packages", "standalone")); candidate != "" {
			return candidate, nil
		}
	}
	self, _ := os.Executable()
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			continue
		}
		candidate := filepath.Join(dir, "codex.exe")
		if self != "" && strings.EqualFold(filepath.Clean(candidate), filepath.Clean(self)) {
			continue
		}
		if codexWrapperExists(candidate) {
			return candidate, nil
		}
	}
	return "", errors.New("no Codex executable found")
}

func codexWrapperExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// A listening port alone survives the daemon. The pump upgrades only
// after both authentication and a successful daemon handshake. Probe the
// same path without opening a thread, then pass through on any failure.
func probeDaemon(endpoint service.CodexWSEndpoint) bool {
	ctx, cancel := context.WithTimeout(context.Background(), codexWrapperProbeBudget)
	defer cancel()
	header := http.Header{}
	header.Set("Authorization", "Bearer "+endpoint.Token)
	socket, err := codex.DialWebSocket(ctx, "ws://127.0.0.1:"+strconv.Itoa(endpoint.Port)+"/", header, codexWrapperProbeBudget)
	if err != nil {
		return false
	}
	socket.Terminate()
	return true
}

// execute runs the real Codex with the decided arguments and reports its exit
// code. The child inherits the console, which the TUI needs for input. When
// record is set the child pid is published under LOCALAPPDATA\Filo\codex-tui
// and heartbeated until the child exits.
func execute(path string, args []string, env [2]string, record bool) int {
	command := exec.Command(path, args...)
	command.Stdin = os.Stdin
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if env[0] != "" {
		block := make([]string, 0, len(os.Environ())+1)
		for _, entry := range os.Environ() {
			if !strings.HasPrefix(entry, env[0]+"=") {
				block = append(block, entry)
			}
		}
		block = append(block, env[0]+"="+env[1])
		command.Env = block
	}
	if err := command.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "filo-codex-wrapper:", err)
		return 1
	}
	stop := func() {}
	if record {
		stop = service.BeginCLITUIRecord(command.Process.Pid, env[0] != "", args...)
	}
	err := command.Wait()
	stop()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		fmt.Fprintln(os.Stderr, "filo-codex-wrapper:", err)
		return 1
	}
	return 0
}
