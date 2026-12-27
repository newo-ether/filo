package codexshim

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The smoke test drives the built shim binary against a real native codex
// executable with a private CODEX_HOME and platform cache, so nothing
// touches the user's live Filo state. It publishes no model calls; the native
// app-server only completes the initialize handshake. Set FILO_SHIM_SMOKE to
// the native executable and FILO_SHIM_EXE to the built shim to run it.
func TestSmokeRealCodex(t *testing.T) {
	codexPath := os.Getenv("FILO_SHIM_SMOKE")
	shimPath := os.Getenv("FILO_SHIM_EXE")
	if codexPath == "" || shimPath == "" {
		t.Skip("set FILO_SHIM_SMOKE and FILO_SHIM_EXE to run the real-codex smoke")
	}
	if _, err := os.Stat(codexPath); err != nil {
		t.Fatalf("native executable is missing: %v", err)
	}
	root := t.TempDir()
	runtimePath := filepath.Join(root, "Filo", RuntimeFileName)
	tokenPath := filepath.Join(root, "Filo", TokenFileName)
	codexHome := filepath.Join(root, "codex-home")

	// The shim and the second client must meet through normal discovery,
	// without ever looking under the account running the test.
	t.Setenv("USERPROFILE", root)
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv("XDG_CACHE_HOME", root)
	t.Setenv("CODEX_HOME", codexHome)
	t.Setenv(realCodexOverride, codexPath)
	// The native executable refuses to start when CODEX_HOME does not exist.
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(shimPath, "app-server", "--listen", "ws://127.0.0.1:1", "--stdio")
	command.Env = os.Environ()
	paths := CandidateRuntimePaths()
	if len(paths) == 0 {
		t.Fatal("no test publication path")
	}
	for _, path := range paths {
		rel, err := filepath.Rel(root, path)
		if err != nil || !filepath.IsLocal(rel) {
			t.Fatal("publication escaped the test directory")
		}
	}
	stdinReader, stdinWriter := io.Pipe()
	stdoutReader, stdoutWriter := io.Pipe()
	command.Stdin, command.Stdout = stdinReader, stdoutWriter
	command.Stderr = os.Stderr
	if err := command.Start(); err != nil {
		t.Fatalf("cannot start the shim: %v", err)
	}
	waited := make(chan error, 1)
	go func() {
		defer close(waited)
		waited <- command.Wait()
	}()
	defer func() {
		_ = command.Process.Kill()
		// Closing the Desktop-side stdin pipe releases the exec copy goroutine;
		// otherwise command.Wait() blocks forever after a failure.
		_ = stdinReader.Close()
		_ = stdoutReader.Close()
		_ = stdoutWriter.Close()
		select {
		case <-waited:
		case <-time.After(10 * time.Second):
		}
	}()

	var record RuntimeRecord
	var discoverErr error
	deadline := time.Now().Add(90 * time.Second)
	for {
		record, discoverErr = Discover(runtimePath)
		if discoverErr == nil {
			break
		}
		select {
		case err := <-waited:
			t.Fatalf("shim exited before publishing the runtime record: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("runtime record never published: %v", discoverErr)
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Logf("shim published port %d pid %d codex %s", record.Port, record.PID, record.CodexPath)
	if resolved, err := filepath.EvalSymlinks(codexPath); err == nil && record.CodexPath != resolved {
		t.Errorf("record codex %q, want %q", record.CodexPath, resolved)
	}
	if _, err := os.Stat(tokenPath); err != nil {
		t.Errorf("token file missing: %v", err)
	}

	// One initialize round trip through the Desktop-facing stdio bridge.
	fmt.Fprintln(stdinWriter, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"clientInfo":{"name":"filo-smoke","title":"smoke","version":"0.0.0"},"capabilities":{"experimentalApi":true}}}`)
	lines := make(chan string, 4)
	go func() {
		scanner := bufio.NewScanner(stdoutReader)
		scanner.Buffer(make([]byte, 0, 1024*1024), 16*1024*1024)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	var response string
	select {
	case response = <-lines:
		if response == "" {
			t.Fatal("stdout bridge ended without an answer")
		}
	case err := <-waited:
		t.Fatalf("shim exited before answering: %v", err)
	case <-time.After(60 * time.Second):
		t.Fatal("initialize answer never arrived")
	}
	if !strings.Contains(response, `"id":1`) {
		t.Fatalf("unexpected initialize answer: %.300s", response)
	}
	t.Logf("initialize answered: %.160s", response)

	// A second client joins the published endpoint exactly as Filo does.
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	rendezvous, err := JoinDefault(ctx, 30*time.Second)
	if err != nil {
		t.Fatalf("second client cannot join: %v", err)
	}
	rendezvous.Host.Close()
	if rendezvous.Record != record {
		t.Fatal("second client did not join the original host")
	}

	stdinWriter.Close()
	select {
	case err := <-waited:
		if err != nil {
			t.Fatalf("shim exit: %v", err)
		}
		if code := command.ProcessState.ExitCode(); code != 0 {
			t.Fatalf("shim exit code = %d, want 0", code)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("shim never exited after stdin closed")
	}
	for _, path := range []string{runtimePath, tokenPath} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("publication survived the shutdown at %s: %v", filepath.Base(path), err)
		}
	}
}
