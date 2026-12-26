package service

import (
	"errors"
	"github.com/newo-ether/filo/internal/codex"
)

// shuttingDown is the RPC refusal of a draining helper.
func shuttingDown() *codex.RpcError {
	return &codex.RpcError{Message: taskSessionsShuttingDown, Code: f64(-32600)}
}

// drainingError refuses an acquisition after the factory handed it a connection.
func drainingError() error { return errors.New(taskSessionsShuttingDown) }

// notReady is the refusal of a message the native runtime cannot accept.
func notReady() *codex.RpcError {
	return &codex.RpcError{Message: "Native task is not ready", Code: f64(-32600)}
}

// activeTurnChanged is the refusal of a stop that names a turn the native runtime
// no longer reports.
func activeTurnChanged() *codex.RpcError {
	return &codex.RpcError{Message: "Native active turn changed", Code: f64(-32600)}
}

// pendingOperation is the refusal of a shutdown while a native mutation runs.
func pendingOperation() *codex.RpcError {
	return &codex.RpcError{Message: "A native operation is still pending", Code: f64(-32600)}
}

// containsTurn reports whether one turn identity is excluded from a page.
func containsTurn(turns []string, id string) bool {
	for _, turn := range turns {
		if turn == id {
			return true
		}
	}
	return false
}
