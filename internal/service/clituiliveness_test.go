package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCLITUICommandLineClassification(t *testing.T) {
	interactive := []string{
		`"C:\codex.exe"`,
		`"C:\codex.exe" resume`,
		`"C:\codex.exe" --model gpt-6 resume 01a2643c`,
		`"C:\codex.exe" -c model_reasoning_effort=high`,
	}
	for _, commandLine := range interactive {
		if !cliTUICommandLine(commandLine) {
			t.Fatalf("classified as non-interactive: %s", commandLine)
		}
	}
	nonInteractive := []string{
		`"C:\codex.exe" exec "hello"`,
		`"C:\codex.exe" e "hello"`,
		`"C:\codex.exe" review`,
		`"C:\codex.exe" app-server`,
		`"C:\codex.exe" mcp`,
		`"C:\codex.exe" mcp serve`,
		`"C:\codex.exe" login`,
		`"C:\codex.exe" debug`,
		`"C:\codex.exe" delete 01a2643c`,
		`"" `,
	}
	for _, commandLine := range nonInteractive {
		if cliTUICommandLine(commandLine) {
			t.Fatalf("classified as interactive: %s", commandLine)
		}
	}
	if cliTUICommandLine("") {
		t.Fatal("empty command line must not be interactive")
	}
}

func TestCLITUICommandLineTokensHonourQuotes(t *testing.T) {
	tokens := cliCommandLineTokens(`"C:\Program Files\codex.exe" --model "gpt 6" resume`)
	want := []string{`C:\Program Files\codex.exe`, `--model`, `gpt 6`, `resume`}
	if len(tokens) != len(want) {
		t.Fatalf("tokens=%q", tokens)
	}
	for index := range want {
		if tokens[index] != want[index] {
			t.Fatalf("tokens=%q want %q", tokens, want)
		}
	}
}

func TestCLITUIDirectoryKeyNormalizesWindowsPaths(t *testing.T) {
	base := cliTUIDirectoryKey(`C:\workspace\Project`)
	for _, variant := range []string{`c:\WORKSPACE\project\`, `\\?\C:\workspace\project`} {
		if key := cliTUIDirectoryKey(variant); key != base {
			t.Fatalf("key(%q)=%q want %q", variant, key, base)
		}
	}
	if cliTUIDirectoryKey(`\\?\UNC\host\share\dir`) != cliTUIDirectoryKey(`\\host\share\dir\`) {
		t.Fatal("UNC normalization diverged")
	}
}

func TestCLITUIRetainThreadsDirectTerminal(t *testing.T) {
	now := time.Now()
	thread := cliDaemonThread{ID: "thread-1", Cwd: `C:\work\project`, CreatedAt: now.Add(-time.Hour), UpdatedAt: now}
	live := cliTUIProcess{PID: 10, Created: now.Add(-2 * time.Minute), Cwd: `c:\WORK\project\`}
	kept := cliTUIOwners([]cliDaemonThread{thread}, []cliTUIProcess{live}, "")
	if _, ok := kept[thread.ID]; !ok {
		t.Fatal("live terminal in the same directory lost its thread")
	}
}

func TestCLITUIRetainThreadsRejectsLateProcess(t *testing.T) {
	now := time.Now()
	thread := cliDaemonThread{ID: "thread-1", Cwd: `C:\work\project`, CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour)}
	late := cliTUIProcess{PID: 10, Created: now.Add(-time.Minute), Cwd: `C:\work\project`}
	kept := cliTUIOwners([]cliDaemonThread{thread}, []cliTUIProcess{late}, "")
	if _, ok := kept[thread.ID]; ok {
		t.Fatal("process started after the thread died kept the thread")
	}
}

func TestCLITUIRetainThreadsOneProcessOneThread(t *testing.T) {
	now := time.Now()
	older := cliDaemonThread{ID: "older", Cwd: `C:\work\same`, CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-time.Hour)}
	newer := cliDaemonThread{ID: "newer", Cwd: `C:\work\same`, CreatedAt: now.Add(-time.Minute), UpdatedAt: now}
	live := cliTUIProcess{PID: 10, Created: now.Add(-30 * time.Second), Cwd: `C:\work\same`}
	kept := cliTUIOwners([]cliDaemonThread{older, newer}, []cliTUIProcess{live}, "")
	if _, ok := kept["older"]; ok {
		t.Fatal("the stale thread reused a single live process")
	}
	if kept["newer"].PID != live.PID {
		t.Fatal("the live thread was dropped")
	}
}

func TestCLITUIRetainThreadsElevatedRemoteLaunch(t *testing.T) {
	now := time.Now()
	workdir := `C:\Users\term\.codex\app-server-daemon\workdir`
	thread := cliDaemonThread{ID: "remote", Cwd: workdir, CreatedAt: now.Add(-10 * time.Second), UpdatedAt: now}
	recorded := cliTUIProcess{PID: 20, Created: now.Add(-20 * time.Second), Cwd: `C:\Users\term`, Recorded: true}
	kept := cliTUIOwners([]cliDaemonThread{thread}, []cliTUIProcess{recorded}, workdir)
	if _, ok := kept[thread.ID]; !ok {
		t.Fatal("elevated launch in the daemon workdir lost its thread")
	}
}

func TestCLITUIRetainThreadsDirectlyObservedRemoteLaunch(t *testing.T) {
	now := time.Now()
	workdir := `C:\Users\term\.codex\app-server-daemon\workdir`
	thread := cliDaemonThread{ID: "remote", Cwd: workdir, CreatedAt: now.Add(-10 * time.Second), UpdatedAt: now}
	observed := cliTUIProcess{PID: 21, Created: now.Add(-20 * time.Second), Cwd: `C:\Users\term`, Remote: true}
	kept := cliTUIOwners([]cliDaemonThread{thread}, []cliTUIProcess{observed}, workdir)
	if _, ok := kept[thread.ID]; !ok {
		t.Fatal("a directly observed --remote launch lost its workdir thread")
	}
}

func TestCLITUIRetainThreadsPlainProcessCannotOwnWorkdirThread(t *testing.T) {
	now := time.Now()
	workdir := `C:\Users\term\.codex\app-server-daemon\workdir`
	thread := cliDaemonThread{ID: "remote", Cwd: workdir, CreatedAt: now.Add(-10 * time.Second), UpdatedAt: now}
	plain := cliTUIProcess{PID: 22, Created: now.Add(-20 * time.Second), Cwd: `C:\Users\term`}
	kept := cliTUIOwners([]cliDaemonThread{thread}, []cliTUIProcess{plain}, workdir)
	if _, ok := kept[thread.ID]; ok {
		t.Fatal("an unrelated plain terminal kept a workdir thread")
	}
}

func TestCLITUIIsRemote(t *testing.T) {
	if !cliTUIIsRemote(`"C:\codex.exe" --remote ws://127.0.0.1:1/ --remote-auth-token-env TOK`) {
		t.Fatal("--remote launch not detected")
	}
	if cliTUIIsRemote(`"C:\codex.exe" resume`) || cliTUIIsRemote(`"C:\codex.exe"`) {
		t.Fatal("plain launch misdetected as remote")
	}
}

func TestCLITUIRetainThreadsRemoteWindowBounds(t *testing.T) {
	now := time.Now()
	workdir := `C:\codex\app-server-daemon\workdir`
	late := cliDaemonThread{ID: "late", Cwd: workdir, CreatedAt: now.Add(cliTUIRemoteWindowTail + time.Minute), UpdatedAt: now}
	recorded := cliTUIProcess{PID: 20, Created: now.Add(-time.Minute), Cwd: `C:\Users\term`, Recorded: true}
	kept := cliTUIOwners([]cliDaemonThread{late}, []cliTUIProcess{recorded}, workdir)
	if _, ok := kept["late"]; ok {
		t.Fatal("thread created far after the launch kept the thread")
	}
}

func TestCLITUIRetainThreadsDroppedWithoutProcess(t *testing.T) {
	now := time.Now()
	thread := cliDaemonThread{ID: "orphan", Cwd: `C:\work\project`, CreatedAt: now.Add(-time.Hour), UpdatedAt: now}
	if kept := cliTUIOwners([]cliDaemonThread{thread}, nil, ""); len(kept) != 0 {
		t.Fatal("thread survived without any live process")
	}
}

func TestCLIThreadUnixTime(t *testing.T) {
	if got := cliThreadUnixTime(float64(time.Unix(1796978378, 0).Unix())); got.IsZero() {
		t.Fatal("valid unix seconds were rejected")
	}
	for _, value := range []any{nil, "text", float64(0), float64(-5), float64(5e10)} {
		if !cliThreadUnixTime(value).IsZero() {
			t.Fatalf("implausible timestamp accepted: %v", value)
		}
	}
}

func setTerminalRecordRoot(t *testing.T, root string) {
	t.Helper()
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv("XDG_DATA_HOME", root)
}

func TestCLITUIRecordRoundTrip(t *testing.T) {
	setTerminalRecordRoot(t, t.TempDir())
	substituteCLITUIProfileLocal(t, t.TempDir())
	now := time.Now().UTC().Truncate(time.Millisecond)
	record := cliTUIRecord{Version: 1, ChildPID: 4242, ChildStart: now.Format(time.RFC3339Nano),
		Cwd: `C:\work\project`, Injected: true, Heartbeat: now.Format(time.RFC3339Nano)}
	path, err := WriteCLITUIRecord(record)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != "tui-4242.json" {
		t.Fatalf("record path=%q", path)
	}
	processes, err := ReadCLITUIProcesses(now, func(pid int) bool { return pid == 4242 })
	if err != nil || len(processes) != 1 || processes[0].PID != 4242 || !processes[0].Recorded ||
		!processes[0].Remote || !processes[0].Created.Equal(now) || processes[0].Cwd != record.Cwd {
		t.Fatalf("processes=%+v err=%v", processes, err)
	}
	if processes, err := ReadCLITUIProcesses(now, func(int) bool { return false }); err != nil || len(processes) != 0 {
		t.Fatalf("dead child kept: %+v %v", processes, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	// A stale heartbeat is ignored, and an over-age record is removed.
	stale := record
	stale.ChildPID = 4343
	stale.Heartbeat = now.Add(-time.Hour).Format(time.RFC3339Nano)
	if _, err := WriteCLITUIRecord(stale); err != nil {
		t.Fatal(err)
	}
	expired := stale
	expired.ChildPID = 4444
	expired.ChildStart = now.Add(-48 * time.Hour).Format(time.RFC3339Nano)
	expired.Heartbeat = now.Add(-48 * time.Hour).Format(time.RFC3339Nano)
	if _, err := WriteCLITUIRecord(expired); err != nil {
		t.Fatal(err)
	}
	if processes, err := ReadCLITUIProcesses(now, func(int) bool { return true }); err != nil || len(processes) != 0 {
		t.Fatalf("stale or expired record counted: %+v %v", processes, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "tui-4444.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired record was not removed: %v", err)
	}
}

func TestCLITUIRecordRejectsInvalidInput(t *testing.T) {
	setTerminalRecordRoot(t, t.TempDir())
	substituteCLITUIProfileLocal(t, t.TempDir())
	if _, err := WriteCLITUIRecord(cliTUIRecord{}); err == nil {
		t.Fatal("empty record accepted")
	}
	bad := cliTUIRecord{Version: 2, ChildPID: 1, Cwd: `C:\x`, Heartbeat: "now"}
	if _, err := WriteCLITUIRecord(bad); err == nil {
		t.Fatal("unknown version accepted")
	}
}

func TestBeginCLITUIRecordLifecycle(t *testing.T) {
	root := t.TempDir()
	setTerminalRecordRoot(t, root)
	substituteCLITUIProfileLocal(t, t.TempDir())
	stop := BeginCLITUIRecord(9001, false)
	directory := filepath.Join(root, cliTUIRecordDirectoryName, cliTUIRecordSubdirectory)
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 1 {
		t.Fatalf("record missing: entries=%v err=%v", entries, err)
	}
	body, err := os.ReadFile(filepath.Join(directory, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	var record cliTUIRecord
	if err := json.Unmarshal(body, &record); err != nil || record.ChildPID != 9001 || record.Cwd == "" {
		t.Fatalf("record=%s err=%v", body, err)
	}
	stop()
	if entries, err := os.ReadDir(directory); err != nil || len(entries) != 0 {
		t.Fatalf("record survived stop: entries=%v err=%v", entries, err)
	}
}

func TestCLITUIRecordProfileFallback(t *testing.T) {
	environment := t.TempDir()
	profile := t.TempDir()
	setTerminalRecordRoot(t, environment)
	substituteCLITUIProfileLocal(t, profile)
	// The wrapper publishes under the interactive profile while the helper
	// environment points elsewhere; the fallback directory still yields it.
	directory := filepath.Join(profile, cliTUIRecordDirectoryName, cliTUIRecordSubdirectory)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	record := cliTUIRecord{Version: 1, ChildPID: 5252, ChildStart: now.Format(time.RFC3339Nano),
		Cwd: `C:\work\project`, Injected: true, Heartbeat: now.Format(time.RFC3339Nano)}
	body, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "tui-5252.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	processes, err := ReadCLITUIProcesses(now, func(int) bool { return true })
	if err != nil || len(processes) != 1 || processes[0].PID != 5252 || !processes[0].Remote {
		t.Fatalf("profile fallback lost the record: %+v %v", processes, err)
	}
}

// substituteCLITUIProfileLocal isolates one test from the real profile.
func substituteCLITUIProfileLocal(t *testing.T, directory string) {
	t.Helper()
	original := cliTUIProfileLocal
	cliTUIProfileLocal = func() (string, error) { return directory, nil }
	t.Cleanup(func() { cliTUIProfileLocal = original })
}

func TestCLIDaemonCatalogFiltersByLiveTerminal(t *testing.T) {
	f := newCLIDaemonFixture(t)
	f.factory.home = func(context.Context) (string, error) { return `C:\codex-home`, nil }
	created := float64(time.Now().Add(-time.Hour).Unix())
	updated := float64(time.Now().Unix())
	f.threads[taskSessionsTaskID] = map[string]any{"id": taskSessionsTaskID, "parentThreadId": nil,
		"name": "native terminal", "cwd": `C:\work\project`, "createdAt": created, "updatedAt": updated,
		"status": map[string]any{"type": "idle"}}
	f.factory.tui = func(context.Context) ([]cliTUIProcess, error) {
		return []cliTUIProcess{{PID: 7, Created: time.Now().Add(-2 * time.Minute), Cwd: `c:\WORK\project\`}}, nil
	}
	rows, err := f.factory.catalog(context.Background())
	if err != nil || len(rows) != 1 || rows[0].ID != taskSessionsTaskID {
		t.Fatalf("catalog=%+v err=%v", rows, err)
	}
	if owned, _ := f.factory.Owns(taskSessionsTaskID); !owned {
		t.Fatal("matched thread lost admission authority")
	}

	f.factory.tui = func(context.Context) ([]cliTUIProcess, error) { return nil, nil }
	rows, err = f.factory.catalog(context.Background())
	if err != nil || len(rows) != 0 {
		t.Fatalf("terminal died but thread survived: %+v %v", rows, err)
	}
	if owned, _ := f.factory.Owns(taskSessionsTaskID); owned {
		t.Fatal("dead terminal kept admission authority")
	}

	f.factory.tui = func(context.Context) ([]cliTUIProcess, error) { return nil, errors.New("probe failed") }
	if rows, err := f.factory.catalog(context.Background()); err != nil || len(rows) != 0 {
		t.Fatalf("failed probe kept threads: %+v %v", rows, err)
	}
}

func TestCLIDaemonCatalogThreadTimestampParsing(t *testing.T) {
	f := newCLIDaemonFixture(t)
	f.factory.home = func(context.Context) (string, error) { return `C:\codex-home`, nil }
	// A thread without usable timestamps can never be paired with a process.
	f.threads[taskSessionsTaskID] = map[string]any{"id": taskSessionsTaskID, "parentThreadId": nil,
		"name": "native terminal", "cwd": `C:\work\project`, "createdAt": nil, "updatedAt": "text",
		"status": map[string]any{"type": "idle"}}
	f.factory.tui = func(context.Context) ([]cliTUIProcess, error) {
		return []cliTUIProcess{{PID: 7, Created: time.Now().Add(-time.Minute), Cwd: `C:\work\project`}}, nil
	}
	rows, err := f.factory.catalog(context.Background())
	if err != nil || len(rows) != 0 {
		t.Fatalf("timestampless thread survived: %+v %v", rows, err)
	}
}

func TestCLIControlledStatusNeedsLiveTerminal(t *testing.T) {
	surface, _ := newCLIControlledFixture(t)
	defer surface.Close()
	daemon := newCLIDaemonFixture(t)
	surface.sharedFactory = daemon.factory
	surface.shared = NewTaskSessionsWith(cliControlledMetadata{reader: surface.reader}, surface.TaskSessions.history, daemon.factory)
	runtime := func() (string, error) { return "fixture-codex", nil }
	surface.sharedFactory.tui = func(context.Context) ([]cliTUIProcess, error) { return nil, nil }
	if status := surface.nativeStatus(context.Background(), runtime); status.State != "disconnected" {
		t.Fatalf("no terminal online: %+v", status)
	}
	surface.sharedFactory.tui = func(context.Context) ([]cliTUIProcess, error) {
		return []cliTUIProcess{{PID: 1, Created: time.Now()}}, nil
	}
	if status := surface.nativeStatus(context.Background(), runtime); status.State != "disconnected" {
		t.Fatalf("terminal without an admitted thread reported online: %+v", status)
	}
	surface.sharedFactory.tui = func(context.Context) ([]cliTUIProcess, error) { return nil, nil }
	if status := surface.nativeStatus(context.Background(), runtime); status.State != "disconnected" {
		t.Fatalf("terminal exited but adapter online: %+v", status)
	}
}
