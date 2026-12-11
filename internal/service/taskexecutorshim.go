package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/newo-ether/filo/internal/codex"
	"github.com/newo-ether/filo/internal/codexshim"
)

// shimConnectTimeout bounds one shim join, including its initialize handshake.
const shimConnectTimeout = 30 * time.Second

// runShimBackedExecutor serves one executor directory whose native writer is
// the Codex Desktop shim published on this machine. The shim process, not
// this keeper, owns the native child: the keeper discovers the published
// rendezvous, joins the same endpoint as a second client, and re-discovers
// after every transport loss. There is no child to launch and no guardian to
// bind, because the shim's lifetime belongs to Desktop.
//
// A missing rendezvous before the first publish is ErrNoRuntimeFile: the shim
// is not running here, and the caller keeps its ordinary native-child
// lifecycle. Once work has been published, a missing rendezvous ends the run
// exactly like the dead native child does in the default lifecycle.
func runShimBackedExecutor(directory string, config ExecutorConfig, options ExecutorProcessOptions) error {
	// Exclusive admission mirrors the default lifecycle: a stale record is
	// investigated, never silently overwritten.
	if err := writeExclusive(filepath.Join(directory, executorClaimName),
		[]byte(strconv.Itoa(os.Getpid()))); err != nil {
		return err
	}
	lifecycle := &executorLifecycle{state: ExecutorState{
		Phase:     "starting",
		KeeperPid: os.Getpid(),
		TaskID:    config.TaskID,
	}}
	if err := lifecycle.save(directory); err != nil {
		return err
	}
	diagnostics := executorCreateDiagnostics(directory, config.CreateTrace)
	createContext := withCreateTrace(context.Background(), config.CreateTrace, diagnostics)
	var published bool
	deadline := time.Now().Add(options.startupDeadline())
	for !lifecycle.retiring.Load() {
		err := runShimAttempt(directory, config, options, lifecycle, createContext, &published)
		if errors.Is(err, codexshim.ErrNoRuntimeFile) {
			if !published {
				// The shim is not installed on this machine.
				return err
			}
			// The published writer ended, just like the default lifecycle's
			// dead native child.
			break
		}
		if err != nil {
			if !published && !time.Now().Before(deadline) {
				// No input was ever exposed on a failed first handshake.
				lifecycle.mutate(func(state *ExecutorState) {
					state.Phase = "exited"
					state.URL = nil
				})
				if saveErr := lifecycle.save(directory); saveErr != nil {
					return saveErr
				}
				return err
			}
			// A published executor keeps re-discovering while the record is
			// reachable; an unpublished one retries within its startup budget.
			lifecycle.mutate(func(state *ExecutorState) {
				state.Phase = "disconnected"
				state.URL = nil
			})
			_ = lifecycle.save(directory)
			time.Sleep(options.reconnectDelay())
			continue
		}
		if lifecycle.retiring.Load() {
			break
		}
		// Transport ended without retirement: the shim may have restarted on
		// a fresh endpoint, so discovery runs again.
		lifecycle.mutate(func(state *ExecutorState) {
			state.Phase = "disconnected"
			state.URL = nil
		})
		_ = lifecycle.save(directory)
		time.Sleep(options.reconnectDelay())
	}
	phase := "exited"
	if lifecycle.retiring.Load() {
		phase = "retired"
	}
	lifecycle.mutate(func(state *ExecutorState) {
		state.Phase = phase
		state.URL = nil
	})
	return lifecycle.save(directory)
}

// runShimAttempt joins the shim once, serves the executor on that connection
// and returns when the transport ends. Retirement is signalled through the
// lifecycle record; every other end returns for a fresh discovery.
func runShimAttempt(directory string, config ExecutorConfig, options ExecutorProcessOptions,
	lifecycle *executorLifecycle, createContext context.Context, published *bool) error {
	rendezvous, err := options.ShimConnect(context.Background(), shimConnectTimeout)
	if err != nil {
		return err
	}
	host := rendezvous.Host
	defer host.Close()
	var closedOnce sync.Once
	closed := make(chan struct{})
	var transportGone atomic.Bool
	admitted := ""
	if id := lifecycle.taskID(); id != nil {
		admitted = *id
	}
	executor, err := codex.NewTaskExecutor(host.Rpc, codex.TaskExecutorOptions{
		Token:      config.Token,
		AdmittedID: admitted,
		ReleaseNative: func() error {
			// The shim owns its native lifetime: retirement closes this
			// client connection and nothing else.
			lifecycle.retiring.Store(true)
			host.Close()
			return nil
		},
		RecordTask: func(id string) error {
			lifecycle.mutate(func(state *ExecutorState) { state.TaskID = &id })
			if err := lifecycle.save(directory); err != nil {
				recordCreateStage(createContext, createStageExecutorLifecycleFailed, err)
				return err
			}
			if err := RecordCreatedTask(directory, id); err != nil {
				recordCreateStage(createContext, createStageExecutorProvenanceFailed, err)
				return err
			}
			recordCreateStage(createContext, createStageExecutorProvenanceRecorded, nil)
			return nil
		},
		OnNativeCreated: func() {
			recordCreateStage(createContext, createStageExecutorNativeAcknowledged, nil)
		},
		Idle: options.Idle,
		// The live shim connection is the protection analogue: while the
		// published writer disappears, new native work is refused.
		ProtectedLifetime: func() bool { return !transportGone.Load() },
	})
	if err != nil {
		return err
	}
	// NewTaskExecutor installed its own close handler inside the constructor;
	// this handler keeps that behavior and additionally wakes the attempt.
	host.Rpc.SetClosedHandler(func(error) {
		executor.Disconnect()
		transportGone.Store(true)
		closedOnce.Do(func() { close(closed) })
	})
	// Unknown native state keeps the writer alive for a later verification, so
	// the failure event is deliberately consumed without a reaction.
	executor.SetOnFailure(func(error) {})
	if *published {
		if taskID := lifecycle.taskID(); taskID != nil {
			if _, err := host.Rpc.Request("thread/resume",
				map[string]any{"threadId": *taskID, "excludeTurns": true}); err != nil {
				return err
			}
		}
	}
	url, err := executor.Listen()
	if err != nil {
		return err
	}
	// A ready record is only believable with both endpoints and the owning
	// process named: here the shim's own pid and endpoint play that role.
	nativeURL := rendezvous.Record.URL()
	nativePid := rendezvous.Record.PID
	lifecycle.mutate(func(state *ExecutorState) {
		state.URL = &url
		state.NativeURL = &nativeURL
		state.NativePid = &nativePid
		state.Phase = "ready"
	})
	if err := lifecycle.save(directory); err != nil {
		return err
	}
	*published = true
	<-closed
	return nil
}
