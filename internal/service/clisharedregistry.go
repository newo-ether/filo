package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/newo-ether/filo/internal/codex"
	"github.com/newo-ether/filo/internal/nativejson"
	"github.com/newo-ether/filo/internal/protocol"
)

const cliSharedRecordName = "shared.json"

// A record is only a rendezvous. Online requires both the launcher's live lease
// and an authenticated native handshake, with the selected native home.
type cliSharedRecord struct {
	URL       string        `json:"url"`
	Token     string        `json:"token"`
	Lease     string        `json:"lease"`
	Home      string        `json:"home"`
	Workspace string        `json:"workspace"`
	terminal  cliTUIProcess // observed locally, never trusted from a lease file
}

func cliSharedRoot() (string, error) {
	profile, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(profile, ".filo", "codex-shared"), nil
}

func readCLISharedRecord(directory string) (cliSharedRecord, error) {
	value, err := ReadExecutorFile(directory, cliSharedRecordName)
	if err != nil {
		return cliSharedRecord{}, err
	}
	body, err := json.Marshal(value)
	var record cliSharedRecord
	if err == nil {
		err = json.Unmarshal(body, &record)
	}
	if err != nil || !endpointPattern.MatchString(record.URL) || !tokenPattern.MatchString(record.Token) ||
		!validCLISharedLeaseURL(record.Lease) || !absoluteWorkspace(record.Home) || !absoluteWorkspace(record.Workspace) {
		return cliSharedRecord{}, errors.New("Invalid shared CLI rendezvous")
	}
	return record, nil
}

func validCLISharedLeaseURL(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "http" || parsed.Hostname() != "127.0.0.1" || parsed.User != nil ||
		parsed.Path != "/lease" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	port, err := strconv.Atoi(parsed.Port())
	return err == nil && port > 0 && port <= 65535
}

func cliSharedLease(ctx context.Context, record cliSharedRecord) bool {
	if !validCLISharedLeaseURL(record.Lease) {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, record.Lease, nil)
	if err != nil {
		return false
	}
	request.Header.Set("Authorization", "Bearer "+record.Token)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	return response.StatusCode == http.StatusNoContent
}

type cliSharedFactory struct {
	daemon func(context.Context) (*codex.CodexHost, error)
	// tui lists the live interactive codex terminals. nil keeps the legacy
	// catalog behaviour for test fixtures; production always supplies it.
	tui       func(context.Context) ([]cliTUIProcess, error)
	root      string
	home      func(context.Context) (string, error)
	mu        sync.Mutex
	catalogMu sync.Mutex
	tasks     map[string]cliSharedRecord
	loaded    []string // immutable identities sampled with daemon ownership
}

func (f *cliSharedFactory) Owns(id string) (bool, error) {
	_, ok := f.record(id)
	return ok, nil
}
func (f *cliSharedFactory) record(id string) (cliSharedRecord, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	record, ok := f.tasks[id]
	return record, ok
}
func (f *cliSharedFactory) Close() {}
func (f *cliSharedFactory) Open(ctx context.Context, id *string) (TaskSessionsConnection, error) {
	if id == nil {
		return nil, errors.New("Shared CLI creation belongs to the terminal")
	}
	return f.Follow(ctx, *id)
}
func (f *cliSharedFactory) Follow(ctx context.Context, id string) (TaskSessionsConnection, error) {
	if f.daemon != nil {
		return f.followDaemon(ctx, id)
	}
	f.mu.Lock()
	record, ok := f.tasks[id]
	f.mu.Unlock()
	if !ok || !cliSharedLease(ctx, record) {
		return nil, codexcliUnavailable()
	}
	host, err := f.connect(ctx, record)
	if err != nil {
		return nil, err
	}
	ids, err := daemonLoadedIDs(host)
	if err != nil || !containsTurn(ids, id) {
		host.Close()
		return nil, codexcliUnavailable()
	}
	return &cliSharedConnection{host: host, state: &codex.NativeLiveState{Rpc: host.Rpc, ID: id}, record: record}, nil
}
func codexcliUnavailable() error { return errors.New("Shared native CLI connection is unavailable") }

func (f *cliSharedFactory) connect(ctx context.Context, record cliSharedRecord) (*codex.CodexHost, error) {
	home, err := f.home(ctx)
	if err != nil || !strings.EqualFold(filepath.Clean(home), filepath.Clean(record.Home)) {
		return nil, codexcliUnavailable()
	}
	host, err := codex.ConnectCodexHost(ctx, record.URL, codex.HostOptions{Token: &record.Token, Timeout: 2 * time.Second})
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(filepath.Clean(home), filepath.Clean(host.CodexHome)) {
		host.Close()
		return nil, codexcliUnavailable()
	}
	return host, nil
}

// daemonLoadedIDs reads the bounded loaded-thread identity list of one daemon
// connection. It never resumes or launches anything.
func daemonLoadedIDs(host *codex.CodexHost) ([]string, error) {
	return readLoadedIDs(context.Background(), host, 1)
}

// The shared CLI daemon supports paged discovery. Desktop and legacy owners
// retain their single-page, 30-identity admission contract.
func readLoadedIDs(ctx context.Context, host *codex.CodexHost, pages int) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var ids []string
	cursors := map[string]bool{}
	seen := map[string]int{}
	params := map[string]any{}
	if pages > 1 {
		params["limit"] = 30
	}
	for page := 1; page <= pages; page++ {
		value, err := host.Rpc.RequestContext(ctx, "thread/loaded/list", params, 2*time.Second)
		if err != nil {
			return nil, err
		}
		fields, _ := nativejson.Fields(value)
		values, ok := fields["data"].([]any)
		if !ok || len(ids)+len(values) > pages*30 {
			return nil, errors.New("Invalid or excessive loaded CLI threads")
		}
		for _, value := range values {
			id := nativejson.Text(value)
			if !taskIDPattern.MatchString(id) || seen[id] == page {
				return nil, errors.New("Invalid or duplicate loaded CLI identity")
			}
			if seen[id] == 0 {
				ids = append(ids, id)
			}
			seen[id] = page
		}
		if fields["nextCursor"] == nil {
			return ids, nil
		}
		cursor, ok := fields["nextCursor"].(string)
		if !ok || cursor == "" || len(cursor) > 4096 || cursors[cursor] || len(values) == 0 {
			return nil, errors.New("Invalid loaded CLI cursor")
		}
		cursors[cursor] = true
		params["cursor"] = cursor
	}
	return nil, errors.New("Excessive loaded CLI pages")
}

func (f *cliSharedFactory) catalog(ctx context.Context) (rows []protocol.Session, catalogErr error) {
	f.catalogMu.Lock()
	defer f.catalogMu.Unlock()
	// Publish completed discovery atomically. An in-flight refresh must not
	// route an admitted shared task through another access path. Failed or
	// absent discovery still discards all earlier admission evidence.
	defer func() {
		if catalogErr != nil || len(rows) == 0 {
			f.mu.Lock()
			f.tasks = map[string]cliSharedRecord{}
			f.loaded = nil
			f.mu.Unlock()
		}
	}()
	if f.daemon != nil {
		return f.daemonCatalog(ctx)
	}
	directory, err := os.Open(f.root)
	if errors.Is(err, os.ErrNotExist) {
		return []protocol.Session{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	entries, err := directory.ReadDir(129)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if len(entries) > 128 {
		return nil, errors.New("Shared CLI registry capacity exceeded")
	}
	result := []protocol.Session{}
	tasks := map[string]cliSharedRecord{}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !entry.IsDir() || !uuidPattern.MatchString(entry.Name()) {
			continue
		}
		record, err := readCLISharedRecord(filepath.Join(f.root, entry.Name()))
		if err != nil || !cliSharedLease(ctx, record) {
			continue
		}
		host, err := f.connect(ctx, record)
		if err != nil {
			continue
		}
		ids, readErr := daemonLoadedIDs(host)
		if readErr == nil {
			for _, id := range ids {
				value, err := host.Rpc.RequestTimeout("thread/read", map[string]any{"threadId": id, "includeTurns": false}, 2*time.Second)
				if err != nil {
					continue
				}
				fields, _ := nativejson.Fields(value)
				thread, _ := nativejson.Fields(fields["thread"])
				if nativejson.Text(thread["id"]) != id || thread["parentThreadId"] != nil {
					continue
				}
				if _, duplicate := tasks[id]; duplicate {
					continue
				}
				row, err := cliLiveSession(value, host.Rpc)
				if err != nil {
					continue
				}
				tasks[id] = record
				result = append(result, row)
			}
		}
		host.Close()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.tasks = tasks
	f.mu.Unlock()
	return result, nil
}

func cliLiveSession(value any, host interface {
	Request(string, any) (any, error)
}) (protocol.Session, error) {
	fields, _ := nativejson.Fields(value)
	thread, _ := nativejson.Fields(fields["thread"])
	id := nativejson.Text(thread["id"])
	if !taskIDPattern.MatchString(id) {
		return protocol.Session{}, errors.New("Invalid native thread identity")
	}
	title := nativejson.Text(thread["name"])
	if title == "" {
		title = nativejson.Text(thread["preview"])
	}
	if title == "" {
		title = id
	}
	status, _ := nativejson.Fields(thread["status"])
	state := nativejson.Text(status["type"])
	if state == "" || state == "notLoaded" {
		return protocol.Session{}, errors.New("Native task is no longer loaded")
	}
	updated, _ := thread["updatedAt"].(float64)
	preview, known := nativejson.AsText(thread["preview"])
	return protocol.Session{
		Draft: (known || thread["preview"] == nil) && codex.EmptyThread(host, id, &preview, &state),
		ID:    id, Title: protocol.Text(title), Cwd: nativejson.Text(thread["cwd"]),
		UpdatedAt: updated, Status: protocol.Known(&state),
	}, nil
}

type cliSharedConnection struct {
	host   *codex.CodexHost
	state  *codex.NativeLiveState
	record cliSharedRecord
}

func (c *cliSharedConnection) Transport() *codex.Rpc             { return c.host.Rpc }
func (c *cliSharedConnection) Close()                            { c.host.Close() }
func (c *cliSharedConnection) Observe(method string, params any) { c.state.Receive(method, params) }
func (c *cliSharedConnection) ObserveTurnResponse(result any)    { c.state.AcceptTurnResponse(result) }
func (c *cliSharedConnection) TaskState(id string) (any, error) {
	if !cliSharedLease(context.Background(), c.record) {
		return nil, codexcliUnavailable()
	}
	return c.state.State(id)
}
