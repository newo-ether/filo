package codex

import (
	"strings"
	"testing"
	"time"
)

func TestTaskExecutorSurvivesClientDisappearanceAndVerifiesIdleBeforeRelease(t *testing.T) {
	f := newExecutorFixture(t, executorFixtureOptions{})
	if _, err := f.client.Rpc.Request("thread/start", map[string]any{}); err != nil {
		t.Fatalf("thread/start: %v", err)
	}
	receipt, err := f.client.Rpc.Request("turn/start", map[string]any{
		"threadId":            executorTaskID,
		"clientUserMessageId": "exact-input",
		"input":               []any{map[string]any{"type": "text", "text": "one input"}},
	})
	if err != nil {
		t.Fatalf("turn/start: %v", err)
	}
	if id := executorPath(t, receipt, "turn", "id"); id != "turn" {
		t.Fatalf("the turn receipt = %v", id)
	}
	f.client.Close()
	if retired, err := f.executor.Retire(); retired || err != nil {
		t.Fatalf("retiring an active turn = %v, %v", retired, err)
	}
	time.Sleep(60 * time.Millisecond)
	if released := f.releaseCount(); released != 0 {
		t.Fatalf("a client disconnect released the native writer %d times", released)
	}
	f.notify("item/completed", map[string]any{
		"threadId": executorTaskID,
		"item":     map[string]any{"type": "mcpToolCall"},
	})
	f.complete()
	waitFor(t, "the completed turn to release its native writer", func() bool { return f.releaseCount() == 1 })
	if count := f.countMethod("turn/start"); count != 1 {
		t.Fatalf("turn/start reached the native host %d times", count)
	}
	if last := f.lastMethod(); last != "thread/read" {
		t.Fatalf("retirement ended with the native call %q", last)
	}
}

func TestTaskExecutorReleasesWhenCompletionPrecedesItsReceipt(t *testing.T) {
	f := newExecutorFixture(t, executorFixtureOptions{finishBeforeReceipt: true})
	if _, err := f.client.Rpc.Request("thread/start", map[string]any{}); err != nil {
		t.Fatalf("thread/start: %v", err)
	}
	if _, err := f.client.Rpc.Request("turn/start", map[string]any{"threadId": executorTaskID}); err != nil {
		t.Fatalf("turn/start: %v", err)
	}
	waitFor(t, "the early completion to release its native writer", func() bool { return f.releaseCount() == 1 })
}

func TestTaskExecutorFencesConcurrentCreationAndRetirement(t *testing.T) {
	unblock := make(chan struct{})
	f := newExecutorFixture(t, executorFixtureOptions{holdCreation: unblock})
	creation := make(chan error, 1)
	go func() {
		_, err := f.client.Rpc.Request("thread/start", map[string]any{})
		creation <- err
	}()
	waitFor(t, "the held native creation", func() bool { return f.callCount() == 1 })
	if retired, err := f.executor.Retire(); retired || err != nil {
		t.Fatalf("retiring during creation = %v, %v", retired, err)
	}
	if _, err := f.client.Rpc.Request("thread/start", map[string]any{}); err == nil ||
		!strings.Contains(err.Error(), "already owns") {
		t.Fatalf("the concurrent second creation = %v", err)
	}
	close(unblock)
	if err := <-creation; err != nil {
		t.Fatalf("the held creation: %v", err)
	}
	if ids := f.createdIDs(); len(ids) != 1 || ids[0] != executorTaskID {
		t.Fatalf("recorded task identities = %v", ids)
	}
	if count := f.countMethod("thread/start"); count != 1 {
		t.Fatalf("thread/start reached the native host %d times", count)
	}
	// The client can observe both replies while a server write is still
	// unwinding. Retire must refuse until the last write releases its fence.
	waitFor(t, "both creation replies to finish writing", func() bool {
		f.executor.mu.Lock()
		defer f.executor.mu.Unlock()
		return f.executor.pending == 0
	})
	if retired, err := f.executor.Retire(); !retired || err != nil {
		t.Fatalf("retiring the idle task = %v, %v", retired, err)
	}
	if released := f.releaseCount(); released != 1 {
		t.Fatalf("releases = %d", released)
	}
}

func TestTaskExecutorVerifiesFailedTurnsWithoutAnIndexQuery(t *testing.T) {
	f := newExecutorFixture(t, executorFixtureOptions{})
	if _, err := f.client.Rpc.Request("thread/start", map[string]any{}); err != nil {
		t.Fatalf("thread/start: %v", err)
	}
	if _, err := f.client.Rpc.Request("turn/start", map[string]any{"threadId": executorTaskID}); err != nil {
		t.Fatalf("turn/start: %v", err)
	}
	f.client.Close()
	f.failTurn()
	waitFor(t, "the failed turn to release its native writer", func() bool { return f.releaseCount() == 1 })
	if last := f.lastMethod(); last != "thread/read" {
		t.Fatalf("retirement ended with the native call %q", last)
	}
	if count := f.countMethod("thread/turns/list"); count != 0 {
		t.Fatalf("the executor used an unsupported active index query %d times", count)
	}
}
