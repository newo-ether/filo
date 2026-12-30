package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/newo-ether/filo/internal/codex"
	"github.com/newo-ether/filo/internal/nativejson"
	"github.com/newo-ether/filo/internal/protocol"
)

// Existing native control sockets are the only production shared-CLI endpoint.
// Missing sockets are offline; discovery never initializes or launches Codex.
func existingCLIDaemon(socket, userID string, home func(context.Context) (string, error), verify func(context.Context, codex.LocalDaemonIdentity) error) func(context.Context) (*codex.CodexHost, error) {
	return func(ctx context.Context) (*codex.CodexHost, error) {
		selected, err := home(ctx)
		if err != nil {
			return nil, err
		}
		path := socket
		if path == "" {
			path = filepath.Join(selected, "app-server-control", "app-server-control.sock")
		}
		if _, err := os.Lstat(path); err != nil {
			return nil, codexcliUnavailable()
		}
		return codex.ConnectLocalDaemon(ctx, codex.LocalDaemonOptions{SocketPath: path, UserID: userID,
			Timeout: 2 * time.Second, VerifyIdentity: verify})
	}
}

func (f *cliSharedFactory) daemonCatalog(ctx context.Context) ([]protocol.Session, error) {
	host, err := f.daemon(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// No daemon observation is different from an empty loaded list.
		f.mu.Lock()
		f.tasks, f.loaded, f.observed = map[string]cliSharedRecord{}, nil, nil
		f.mu.Unlock()
		return []protocol.Session{}, nil
	}
	defer host.Close()
	ids, err := readLoadedIDs(ctx, host, 8)
	if err != nil {
		return nil, err
	}
	threads := make([]cliDaemonThread, 0, len(ids))
	rows := make([]protocol.Session, 0, len(ids))
	for _, id := range ids {
		if err := protocol.ValidateScope(ctx); err != nil {
			return nil, err
		}
		value, err := host.Rpc.RequestTimeout("thread/read", map[string]any{"threadId": id, "includeTurns": false}, 2*time.Second)
		if err != nil {
			continue
		}
		fields, _ := nativejson.Fields(value)
		thread, _ := nativejson.Fields(fields["thread"])
		// Newer daemons also keep background work (including an ephemeral
		// thread_title task) in loaded/list. Its cwd and update time can
		// otherwise displace the actual conversation on the same TUI.
		if nativejson.Text(thread["id"]) != id || thread["parentThreadId"] != nil ||
			thread["ephemeral"] == true || (thread["threadSource"] != nil && thread["threadSource"] != "user") {
			continue
		}
		row, err := cliLiveSession(value)
		if err != nil {
			continue
		}
		candidate := cliDaemonThread{ID: id, Cwd: nativejson.Text(thread["cwd"]),
			nativeCLI: nativejson.Text(thread["source"]) == "cli" || nativejson.Text(thread["originator"]) == "codex-tui",
			CreatedAt: cliThreadUnixTime(thread["createdAt"]), UpdatedAt: cliThreadUnixTime(thread["updatedAt"])}
		if nativejson.Text(thread["preview"]) == "" {
			candidate.stabilizeEmptyTimes()
		}
		threads = append(threads, candidate)
		rows = append(rows, row)
	}
	var owners map[string]cliTUIProcess
	var observed *cliObservation
	if f.tui != nil {
		// A loaded thread outlives its terminal, so the catalog only keeps the
		// threads one live interactive process can own. A failed probe keeps
		// nothing rather than guessing.
		processes, probeErr := f.tui(ctx)
		if probeErr != nil || ctx.Err() != nil {
			processes = nil
		}
		home := ""
		if f.home != nil {
			home, err = f.home(ctx)
			if err != nil {
				return nil, err
			}
		}
		f.mu.Lock()
		previous := f.observed
		f.mu.Unlock()
		observed = observeCLITerminals(previous, home, ids, threads, processes)
		owners = observed.owners
		keptThreads := threads[:0]
		keptRows := rows[:0]
		for index, thread := range threads {
			if _, matched := owners[thread.ID]; matched {
				keptThreads = append(keptThreads, thread)
				keptRows = append(keptRows, rows[index])
			}
		}
		threads, rows = keptThreads, keptRows
	}
	tasks := make(map[string]cliSharedRecord, len(rows))
	for _, row := range rows {
		tasks[row.ID] = cliSharedRecord{terminal: owners[row.ID]}
	}
	if err := protocol.ValidateScope(ctx); err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.tasks = tasks
	f.loaded = ids
	f.observed = observed
	f.mu.Unlock()
	return rows, nil
}

func (f *cliSharedFactory) followDaemon(ctx context.Context, id string) (TaskSessionsConnection, error) {
	record, owned := f.record(id)
	if !owned {
		return nil, codexcliUnavailable()
	}
	if err := protocol.ValidateScope(ctx); err != nil {
		return nil, err
	}
	host, err := f.daemon(ctx)
	if err != nil {
		return nil, err
	}
	ids, err := readLoadedIDs(ctx, host, 8)
	if scopeErr := protocol.ValidateScope(ctx); scopeErr != nil {
		host.Close()
		return nil, scopeErr
	}
	if err != nil || !containsTurn(ids, id) {
		host.Close()
		return nil, errors.New("Native CLI thread is no longer loaded; it was not resumed")
	}
	if !f.live(ctx, id) {
		host.Close()
		return nil, protocol.ErrSessionGone
	}
	if latest, ok := f.record(id); !ok || latest != record {
		host.Close()
		return nil, protocol.ErrSessionGone
	}
	return &daemonConnection{host: host, record: record, state: &codex.NativeLiveState{Rpc: host.Rpc, ID: id}}, nil
}

// daemonConnection is one thread-scoped connection to the shared daemon. It
// projects the loaded thread's live state instead of an executor's private
// task state, and owns only its own transport.
type daemonConnection struct {
	record cliSharedRecord
	host   *codex.CodexHost
	state  *codex.NativeLiveState
}

func (c *daemonConnection) Transport() *codex.Rpc             { return c.host.Rpc }
func (c *daemonConnection) Close()                            { c.host.Close() }
func (c *daemonConnection) Observe(method string, params any) { c.state.Receive(method, params) }
func (c *daemonConnection) ObserveTurnResponse(result any)    { c.state.AcceptTurnResponse(result) }
func (c *daemonConnection) TaskState(id string) (any, error)  { return c.state.WithQuestion(id) }

// SharedDaemon marks this connection as an already loaded daemon thread. Attach
// uses resume only to subscribe; it never loads an unloaded historical identity.
func (c *daemonConnection) SharedDaemon() {}
