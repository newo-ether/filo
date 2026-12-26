package service

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/newo-ether/filo/internal/codex"
	"github.com/newo-ether/filo/internal/codexshim"
	"github.com/newo-ether/filo/internal/nativejson"
	"github.com/newo-ether/filo/internal/protocol"
)

// A keeper can outlive a failed resume. Its existence does not establish that
// the app-server on the other end owns this thread.
type desktopConnections struct {
	TaskSessionsFactory
	transport *shimTransport
	home      func(context.Context) (string, error)
}

// Windows enforces byte-range locks even on an empty lock file. A read never
// acquires, creates, deletes or releases a writer lock. An idle file left on
// disk is harmless. The native server still makes the final admission decision.
func writerUnavailable(home, id string) bool {
	if !taskIDPattern.MatchString(id) {
		return true
	}
	file, err := os.Open(filepath.Join(home, "thread-writer-locks", id+".lock"))
	if os.IsNotExist(err) {
		return false
	}
	if err != nil {
		return true
	}
	defer file.Close()
	var probe [1]byte
	_, err = file.Read(probe[:])
	return err != nil && err != io.EOF
}

func (d *desktopConnections) idleBlocked(ctx context.Context, id string) bool {
	home, err := d.home(ctx)
	if err != nil {
		return true
	}
	return writerUnavailable(home, id)
}

func (d *desktopConnections) Open(ctx context.Context, id *string) (TaskSessionsConnection, error) {
	if id != nil && d.idleBlocked(ctx, *id) {
		return nil, CodexRpcError("Thread already has an active writer", -32600)
	}
	return d.TaskSessionsFactory.Open(ctx, id)
}

func (d *desktopConnections) Follow(ctx context.Context, id string) (TaskSessionsConnection, error) {
	keeper, err := d.TaskSessionsFactory.Follow(ctx, id)
	if err != nil || !d.transport.isShim() {
		return keeper, err
	}
	home, err := d.home(ctx)
	if err != nil {
		if keeper != nil {
			keeper.Close()
		}
		return nil, err
	}
	if keeper != nil {
		// A previously admitted keeper can still be following the old server
		// after a transport rotation. Prefer its exact positive turn evidence.
		value, readErr := keeper.Transport().Request("filo/task/state", map[string]any{"threadId": id})
		fields, _ := nativejson.Fields(value)
		thread, _ := nativejson.Fields(fields["thread"])
		if readErr == nil && nativejson.Text(thread["id"]) == id {
			return keeper, nil
		}
		keeper.Close()
		if readErr != nil {
			return nil, nil
		}
	}
	return d.loadedOwner(ctx, id, home)
}

// Subscribe only to a thread already loaded by the adopted Desktop. Recheck
// the rendezvous, account home and loaded set on the new authenticated socket.
// Any failure leaves the history path intact and never allocates an executor.
func (d *desktopConnections) loadedOwner(ctx context.Context, id, home string) (TaskSessionsConnection, error) {
	t := d.transport
	t.mu.Lock()
	host, record, available := t.host, t.record, t.haveRecord && t.source == "shim"
	t.mu.Unlock()
	if !available || host == nil || !sameDesktopHome(host, home) {
		return nil, nil
	}
	ids, err := daemonLoadedIDs(host)
	if err != nil || !containsTurn(ids, id) {
		return nil, nil
	}
	if err := protocol.ValidateScope(ctx); err != nil {
		return nil, err
	}
	joined, err := t.probe(ctx, t.timeout)
	if err != nil || joined == nil || joined.Host == nil {
		return nil, nil
	}
	client := joined.Host
	if !sameRuntimeRecord(record, joined.Record) || !sameDesktopHome(client, home) {
		client.Close()
		return nil, nil
	}
	ids, err = daemonLoadedIDs(client)
	if err != nil || !containsTurn(ids, id) || !d.current(record) {
		client.Close()
		return nil, nil
	}
	if err := protocol.ValidateScope(ctx); err != nil {
		client.Close()
		return nil, err
	}
	state := &codex.NativeLiveState{Rpc: client.Rpc, ID: id}
	return &desktopOwner{daemonConnection: &daemonConnection{host: client, state: state},
		current: func() bool { return d.current(record) }}, nil
}

func sameDesktopHome(host *codex.CodexHost, home string) bool {
	return filepath.IsAbs(home) && strings.EqualFold(filepath.Clean(home), filepath.Clean(host.CodexHome))
}

func (d *desktopConnections) current(record codexshim.RuntimeRecord) bool {
	t := d.transport
	t.mu.Lock()
	defer t.mu.Unlock()
	return !t.stopped && t.source == "shim" && t.host != nil && t.haveRecord && sameRuntimeRecord(t.record, record)
}

type desktopOwner struct {
	*daemonConnection
	current func() bool
}

func (c *desktopOwner) TaskState(id string) (any, error) {
	if !c.current() {
		c.Close()
		return nil, taskAccessChanged()
	}
	value, err := c.state.WithQuestion(id)
	if err != nil {
		c.Close()
	}
	return value, err
}

func (c *desktopOwner) answer(params any) (any, error) {
	if !c.current() {
		return nil, taskAccessChanged()
	}
	return c.state.AnswerQuestion(params)
}

func (s *TaskSessions) questionHandler(id string, connection TaskSessionsConnection) func(map[string]any) {
	var receive func(map[string]any) bool
	switch owner := connection.(type) {
	case *desktopOwner:
		receive = func(packet map[string]any) bool { return owner.current() && owner.state.ReceiveQuestion(packet) }
	case *daemonConnection:
		receive = owner.state.ReceiveQuestion
	default:
		return nil
	}
	return func(packet map[string]any) {
		if receive(packet) {
			s.notifyChanged(id)
		}
	}
}
