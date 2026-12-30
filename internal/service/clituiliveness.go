package service

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A loaded daemon thread carries no liveness signal: source, originator,
// status and attachedToThreadId all stay unchanged after the terminal exits,
// and the daemon keeps the thread loaded indefinitely. Liveness therefore
// comes from the processes themselves. The helper observes non-elevated
// interactive codex processes directly; an elevated terminal hides its child
// behind an integrity boundary, so the codex wrapper publishes one rendezvous
// record per launch and refreshes its heartbeat while the child lives.
// Anything the two sources cannot pair with a live process is dropped.

const (
	// cliTUIRecordDirectoryName is the per-user Filo directory holding records.
	cliTUIRecordDirectoryName = "Filo"
	// cliTUIRecordSubdirectory keeps records separate from the pump endpoint.
	cliTUIRecordSubdirectory = "codex-tui"
	// cliTUIRecordFreshness bounds how old one heartbeat may be. The wrapper
	// refreshes every five seconds, so twenty tolerate scheduling delays.
	cliTUIRecordFreshness = 20 * time.Second
	// cliTUIRecordMaxAge bounds record retention; older files are removed.
	cliTUIRecordMaxAge = 24 * time.Hour
	// cliTUIRecordCapacity limits the record directory scan.
	cliTUIRecordCapacity = 128
)

// errProcessMemoryShort marks one failed cross-process memory read.
var errProcessMemoryShort = errors.New("Codex process memory read failed")

// errCLITUIProfile marks one failed user profile resolution.
var errCLITUIProfile = errors.New("Codex user profile lookup failed")

// cliTUIProfileLocal resolves the token user's LocalAppData; tests substitute it.
var cliTUIProfileLocal = cliTUIProfileLocalAppData

const (
	// cliTUIHeartbeatInterval is the wrapper's record refresh period.
	cliTUIHeartbeatInterval = 5 * time.Second
	// cliTUIRemoteWindowLead allows small clock offsets before one launch.
	cliTUIRemoteWindowLead = 30 * time.Second
	// cliTUIRemoteWindowTail bounds how long after one launch a thread may
	// appear; an observed TUI registers its thread within about a minute.
	cliTUIRemoteWindowTail = 5 * time.Minute
	// Native timestamps can be truncated to whole seconds. A wider grace
	// period would let a quick exit and relaunch inherit the closed task.
	cliTUIDirectTolerance = time.Second
)

type cliSelection struct {
	id    string
	epoch uint64
}

// cliTUIProcess is one live interactive codex terminal observed from the
// helper side. A recorded process cannot be inspected directly; its directory
// and creation time come from the wrapper's launch-time record. Remote marks
// the wrapper's --remote bridge launch, whose daemon thread lives in the
// daemon workdir instead of the terminal directory.
type cliTUIProcess struct {
	selection cliSelection
	PID       int
	Created   time.Time
	Cwd       string
	Recorded  bool
	Remote    bool
	ResumeID  string
}

// cliTUIRecord is the wrapper's per-launch rendezvous, written atomically
// under the user data directory and refreshed until the child exits.
type cliTUIRecord struct {
	launchID   string // File suffix only. A reused PID has a different writer and cleanup path.
	Version    int    `json:"version"`
	ChildPID   int    `json:"childPid"`
	ChildStart string `json:"childStart"`
	Cwd        string `json:"cwd"`
	Injected   bool   `json:"injected"`
	ResumeID   string `json:"resumeId,omitempty"`
	Heartbeat  string `json:"heartbeat"`
}

// cliDaemonThread is one loaded daemon thread reduced to its liveness inputs.
type cliDaemonThread struct {
	opened    time.Time
	nativeCLI bool
	ID        string
	Cwd       string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func cliTUIRecordDirectory() (string, error) {
	directories := cliTUIRecordDirectories()
	if len(directories) == 0 {
		return "", errors.New("no Codex TUI record directory is resolvable")
	}
	return directories[0], nil
}

// Probe the host data directory and, on Windows, also the profile of
// the process token when a service inherited a different environment.
func cliTUIRecordDirectories() []string {
	directories := []string{}
	seen := map[string]bool{}
	addDirectory := func(path string) {
		if path != "" && !seen[path] {
			seen[path] = true
			directories = append(directories, path)
		}
	}
	if base := localDataDir(); filepath.IsAbs(base) {
		addDirectory(filepath.Join(base, cliTUIRecordDirectoryName, cliTUIRecordSubdirectory))
	}
	if local, err := cliTUIProfileLocal(); err == nil && filepath.IsAbs(local) {
		addDirectory(filepath.Join(local, cliTUIRecordDirectoryName, cliTUIRecordSubdirectory))
	}
	return directories
}

// BeginCLITUIRecord publishes one wrapper record for a launched codex child
// and refreshes its heartbeat until the returned stop runs. A write failure
// degrades to no record: the wrapper must never fail a launch over telemetry.
func BeginCLITUIRecord(childPID int, injected bool, launchArgs ...string) func() {
	if childPID <= 0 {
		return func() {}
	}
	cwd, err := os.Getwd()
	if err != nil || cwd == "" {
		return func() {}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	record := cliTUIRecord{launchID: "-" + rand.Text(), Version: 1, ChildPID: childPID, ChildStart: cliRecordedStart(childPID, now),
		Cwd: cliLaunchDirectory(cwd, launchArgs), Injected: injected, Heartbeat: now, ResumeID: cliResumeID(launchArgs)}
	return startTUIHeartbeat(record, WriteCLITUIRecord)
}

func startTUIHeartbeat(record cliTUIRecord, write func(cliTUIRecord) (string, error)) func() {
	path, err := write(record)
	if err != nil {
		return func() {}
	}
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(cliTUIHeartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				record.Heartbeat = time.Now().UTC().Format(time.RFC3339Nano)
				if _, err := write(record); err != nil {
					return
				}
			}
		}
	}()
	return sync.OnceFunc(func() {
		close(done)
		<-stopped // A refresh already in progress must finish before the final unlink.
		RemoveCLITUIRecord(path)
	})
}

// WriteCLITUIRecord atomically publishes or refreshes one record.
func WriteCLITUIRecord(record cliTUIRecord) (string, error) {
	if record.Version != 1 || record.ChildPID <= 0 || record.Cwd == "" || record.Heartbeat == "" {
		return "", errors.New("Invalid Codex TUI record")
	}
	directory, err := cliTUIRecordDirectory()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return "", err
	}
	body, err := json.Marshal(record)
	if err != nil {
		return "", err
	}
	path := filepath.Join(directory, "tui-"+strconv.Itoa(record.ChildPID)+record.launchID+".json")
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, body, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		return "", err
	}
	return path, nil
}

// RemoveCLITUIRecord deletes one record after its child exited.
func RemoveCLITUIRecord(path string) {
	if path != "" {
		_ = os.Remove(path)
	}
}

// ReadCLITUIProcesses returns the live recorded processes across every
// candidate record directory. The alive hook is the platform process probe;
// tests substitute it. Records with a stale heartbeat, an implausible
// creation time or a dead child are ignored, and files older than one day are
// removed.
func ReadCLITUIProcesses(now time.Time, alive func(int) bool) ([]cliTUIProcess, error) {
	processes := []cliTUIProcess{}
	scanned := 0
	for _, directory := range cliTUIRecordDirectories() {
		entries, err := os.ReadDir(directory)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		scanned += len(entries)
		if scanned > cliTUIRecordCapacity {
			return nil, errors.New("Codex TUI record capacity exceeded")
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasPrefix(name, "tui-") || !strings.HasSuffix(name, ".json") {
				continue
			}
			path := filepath.Join(directory, name)
			body, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			var record cliTUIRecord
			if err := json.Unmarshal(body, &record); err != nil || record.Version != 1 || record.ChildPID <= 0 {
				continue
			}
			heartbeat, err := time.Parse(time.RFC3339Nano, record.Heartbeat)
			if err != nil {
				continue
			}
			age := now.Sub(heartbeat)
			if age > cliTUIRecordMaxAge {
				_ = os.Remove(path)
				continue
			}
			if age > cliTUIRecordFreshness || age < -cliTUIRecordFreshness {
				continue
			}
			start, err := time.Parse(time.RFC3339Nano, record.ChildStart)
			if err != nil || start.IsZero() || start.After(now.Add(time.Minute)) {
				continue
			}
			if alive != nil && !alive(record.ChildPID) {
				continue
			}
			// A stale launch may precede its replacement. Verify births before deduplication.
			processes = append(processes, cliTUIProcess{PID: record.ChildPID, Created: start,
				Cwd: record.Cwd, Recorded: true, Remote: record.Injected, ResumeID: record.ResumeID})
		}
	}
	return processes, nil
}

// cliTUIProcessSnapshot is the production liveness source: directly
// observable interactive codex processes plus live wrapper records,
// deduplicated by pid.
func cliTUIProcessSnapshot(ctx context.Context) ([]cliTUIProcess, error) {
	processes := enumerateCLITUIProcesses()
	if runtime.GOOS == "linux" {
		// A Windows wrapper record cannot add a Linux TUI or veto native discovery.
		return processes, nil
	}
	seen := make(map[int]bool, len(processes))
	for _, process := range processes {
		seen[process.PID] = true
	}
	records, err := ReadCLITUIProcesses(time.Now(), func(pid int) bool {
		return !seen[pid] && cliTUIRecordChildAlive(pid)
	})
	if err != nil {
		return nil, err
	}
	for _, record := range verifiedTUIRecords(ctx, records) {
		if !seen[record.PID] {
			seen[record.PID] = true
			processes = append(processes, record)
		}
	}
	return processes, nil
}

// cliNonInteractiveSubcommands lists every codex CLI subcommand that never
// opens an interactive session, including the hidden internal ones. The list
// matches the CLI of the deployed 0.180.0 release; a future release adding a
// subcommand needs it appended here.
var cliNonInteractiveSubcommands = map[string]bool{
	"agents": true, "tcp-tunnel": true, "exec": true, "e": true, "review": true,
	"login": true, "git-credential": true, "logout": true, "mcp": true, "plugin": true,
	"app-server": true, "remote-control": true, "app": true, "completion": true,
	"update": true, "doctor": true, "sandbox": true, "debug": true, "execpolicy": true,
	"queue": true, "archive": true, "delete": true, "migrate-rollouts": true,
	"migrate-nfs-db": true, "unarchive": true, "responses-api-proxy": true,
	"exec-server": true, "help": true, "cloud": true, "generate-ts": true, "features": true,
}

// cliCommandLineTokens splits a Windows command line into tokens, honoring
// double quotes. Backslash escaping is not modeled; no codex argument needs it.
func cliCommandLineTokens(commandLine string) []string {
	tokens := []string{}
	current := strings.Builder{}
	inQuotes, started := false, false
	for index := 0; index < len(commandLine); index++ {
		char := commandLine[index]
		switch {
		case char == '"':
			inQuotes = !inQuotes
			started = true
		case (char == ' ' || char == '\t') && !inQuotes:
			if started {
				tokens = append(tokens, current.String())
				current.Reset()
				started = false
			}
		default:
			current.WriteByte(char)
			started = true
		}
	}
	if started {
		tokens = append(tokens, current.String())
	}
	return tokens
}

// cliTUICommandLine reports whether one codex command line opens an
// interactive session. A known non-interactive
// subcommand anywhere in the argument list disqualifies the launch.
func cliTUICommandLine(commandLine string) bool {
	tokens := cliCommandLineTokens(commandLine)
	if len(tokens) == 0 || strings.TrimSpace(tokens[0]) == "" {
		return false
	}
	return InteractiveCodexArgs(tokens[1:])
}

// InteractiveCodexArgs is shared by the optional Windows adapter and
// native discovery. Non-interactive commands must never acquire a lease.
func InteractiveCodexArgs(args []string) bool {
	return interactiveTerminalArgs(args, false)
}

// Embedded TUIs can prove a read-only session with a writer lock. They
// cannot claim a shared daemon task, even when the working directory matches.
func interactiveTerminalArgs(args []string, allowEmbedded bool) bool {
	positional := false
	for i := 0; i < len(args); i++ {
		token := args[i]
		if token == "--" {
			break
		}
		if token == "--cloud" || !allowEmbedded && token == "--no-daemon" || token == "-h" || token == "--help" || token == "-V" || token == "--version" {
			return false
		}
		if cliArgWithValue(token) {
			i++
			continue
		}
		if !positional && !strings.HasPrefix(token, "-") {
			if cliNonInteractiveSubcommands[strings.ToLower(token)] {
				return false
			}
			positional = true
		}
	}
	return true
}

// cliTUIIsRemote reports whether one codex command line carries the --remote
// bridge flag: the wrapper uses it when an elevated terminal cannot reach the
// daemon directly, and its daemon thread lands in the daemon workdir.
func cliTUIIsRemote(commandLine string) bool {
	for _, token := range cliCommandLineTokens(commandLine)[1:] {
		if strings.EqualFold(token, "--remote") || strings.HasPrefix(token, "--remote=") {
			return true
		}
	}
	return false
}

// cliThreadUnixTime converts one daemon thread timestamp, a Unix-seconds
// JSON number, into a local time. A missing or implausible value stays zero
// and the matching rules then refuse the thread.
func cliThreadUnixTime(value any) time.Time {
	seconds, ok := value.(float64)
	if !ok || seconds <= 0 || seconds > 4102444800 {
		return time.Time{}
	}
	return time.Unix(int64(seconds), int64((seconds-float64(int64(seconds)))*float64(time.Second)))
}

// cliTUIDirectoryKey normalizes a Windows path for comparison: strips NT
// prefixes, trims separators and folds case.
func cliTUIDirectoryKey(path string) string {
	// Unix owners with case-distinct directories must never share a route.
	if filepath.Separator == '/' && filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	value := strings.TrimSpace(path)
	switch {
	case strings.HasPrefix(value, `\\?\UNC\`):
		value = `\\` + value[len(`\\?\UNC\`):]
	case strings.HasPrefix(value, `\\?\`), strings.HasPrefix(value, `\??\`):
		value = value[len(`\\?\`):]
	}
	value = strings.TrimRight(value, `\/`)
	return strings.ToLower(value)
}

// cliTUIOwners decides which loaded daemon threads still have a live
// terminal. Pass one pairs each thread, most recently touched first, with the
// newest-started process in the same directory that could have created or
// resumed it; a process started after the thread's last touch never owns it.
// Pass two pairs a thread created in the daemon's remote workdir, or in a
// recorded process's own directory, with a recorded process whose launch
// brackets the thread's last touch. Each process serves at most one thread,
// and anything unmatched is dropped.
func cliTUIOwners(threads []cliDaemonThread, processes []cliTUIProcess, daemonWorkdir string) map[string]cliTUIProcess {
	kept := make(map[string]cliTUIProcess)
	used := make(map[int]bool, len(processes))
	ordered := make([]cliDaemonThread, len(threads))
	copy(ordered, threads)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].UpdatedAt.After(ordered[j].UpdatedAt) })
	for _, thread := range ordered {
		key := cliTUIDirectoryKey(thread.Cwd)
		if key == "" {
			continue
		}
		best := -1
		for index, process := range processes {
			if used[index] || process.Cwd == "" || process.Created.IsZero() {
				continue
			}
			if cliTUIDirectoryKey(process.Cwd) != key {
				continue
			}
			if !cliTerminalCanOwn(process, thread) {
				continue
			}
			if best < 0 || process.Created.After(processes[best].Created) {
				best = index
			}
		}
		if best >= 0 {
			used[best] = true
			kept[thread.ID] = processes[best]
		}
	}
	workdir := cliTUIDirectoryKey(daemonWorkdir)
	for _, thread := range ordered {
		if _, matched := kept[thread.ID]; matched {
			continue
		}
		threadKey := cliTUIDirectoryKey(thread.Cwd)
		if threadKey == "" {
			continue
		}
		best, bestDelta := -1, time.Duration(0)
		for index, process := range processes {
			// Only a wrapper-reported or --remote launch can own a workdir
			// thread; a plain terminal in another directory never can.
			if used[index] || (!process.Recorded && !process.Remote) || process.Created.IsZero() || process.ResumeID != "" {
				continue
			}
			if workdir == "" || threadKey != workdir {
				if cliTUIDirectoryKey(process.Cwd) != threadKey {
					continue
				}
			}
			if process.Created.After(thread.CreatedAt.Add(cliTUIDirectTolerance)) {
				continue
			}
			if thread.CreatedAt.Before(process.Created.Add(-cliTUIRemoteWindowLead)) ||
				thread.CreatedAt.After(process.Created.Add(cliTUIRemoteWindowTail)) {
				continue
			}
			delta := thread.CreatedAt.Sub(process.Created)
			if delta < 0 {
				delta = -delta
			}
			if best < 0 || delta < bestDelta {
				best, bestDelta = index, delta
			}
		}
		if best >= 0 {
			used[best] = true
			kept[thread.ID] = processes[best]
		}
	}
	return kept
}
