package codex

import (
	"errors"
	"testing"
)

func loadedThread(id string, fields map[string]any) map[string]any {
	thread := map[string]any{"id": id}
	for key, value := range fields {
		thread[key] = value
	}
	return map[string]any{"thread": thread}
}

func TestLoadedThreadsKeepsPreviewAndSkipsAnUnreadableThread(t *testing.T) {
	host := stubWith(t, func(c hostCall) (any, error) {
		switch c.method {
		case "thread/loaded/list":
			if _, exists := c.params["cursor"]; exists {
				t.Fatalf("first page leaked a cursor key: %+v", c.params)
			}
			if limit, _ := c.params["limit"].(float64); limit != 100 {
				t.Fatalf("limit = %v", c.params["limit"])
			}
			return map[string]any{"data": []any{"a", "b", "c"}, "nextCursor": nil}, nil
		case "thread/read":
			if turns, _ := c.params["includeTurns"].(bool); turns {
				t.Fatalf("includeTurns = %v", c.params["includeTurns"])
			}
			switch c.params["threadId"] {
			case "a":
				return loadedThread("a", map[string]any{"name": nil, "preview": "Preview text", "cwd": "native-workspace",
					"updatedAt": 9, "status": map[string]any{"type": "idle"}}), nil
			case "b":
				return nil, errors.New("Native task is unavailable")
			}
			// A response that answers for another identity is not this thread.
			return loadedThread("other", map[string]any{"preview": "Wrong"}), nil
		}
		t.Fatalf("unexpected method %q", c.method)
		return nil, nil
	})
	sessions, err := NewNativeMetadata(host).LoadedThreads()
	if err != nil {
		t.Fatalf("loaded threads: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("sessions = %+v, want one readable thread", sessions)
	}
	session := sessions[0]
	if session.ID != "a" || session.Title != "Preview text" || session.Cwd != "native-workspace" ||
		session.UpdatedAt != 9 || !session.Status.Known || session.Status.Value == nil || *session.Status.Value != "idle" {
		t.Fatalf("session = %+v", session)
	}
}

func TestLoadedThreadsKeepsAnEmptyTitleForANewThread(t *testing.T) {
	host := stubWith(t, func(c hostCall) (any, error) {
		if c.method == "thread/loaded/list" {
			return map[string]any{"data": []any{"new"}, "nextCursor": nil}, nil
		}
		if c.method == "thread/turns/list" {
			return map[string]any{"data": []any{}}, nil
		}
		return loadedThread("new", map[string]any{"name": nil, "preview": "", "updatedAt": 1,
			"status": map[string]any{"type": "idle"}}), nil
	})
	sessions, err := NewNativeMetadata(host).LoadedThreads()
	if err != nil {
		t.Fatalf("loaded threads: %v", err)
	}
	// A brand new conversation has no title, and its identity is not one.
	if len(sessions) != 1 || sessions[0].Title != "" || sessions[0].Cwd != "" || !sessions[0].Draft {
		t.Fatalf("sessions = %+v", sessions)
	}
}

func TestLoadedThreadsRefusesAnInvalidCatalog(t *testing.T) {
	for name, page := range map[string]any{
		"missing data":   map[string]any{"nextCursor": nil},
		"duplicate id":   map[string]any{"data": []any{"a", "a"}, "nextCursor": nil},
		"empty identity": map[string]any{"data": []any{""}, "nextCursor": nil},
		"non-text id":    map[string]any{"data": []any{7}, "nextCursor": nil},
	} {
		t.Run(name, func(t *testing.T) {
			host := stubWith(t, func(hostCall) (any, error) { return page, nil })
			if _, err := NewNativeMetadata(host).LoadedThreads(); err == nil {
				t.Fatal("Invalid catalog accepted")
			}
		})
	}
	// A cursor that never advances cannot end the walk.
	host := stubWith(t, func(hostCall) (any, error) {
		return map[string]any{"data": []any{}, "nextCursor": "same"}, nil
	})
	if _, err := NewNativeMetadata(host).LoadedThreads(); err == nil ||
		err.Error() != "Loaded native catalog did not advance" {
		t.Fatalf("repeated cursor err = %v", err)
	}
}

func TestThreadRuntimeReadsTheLiveOwner(t *testing.T) {
	host := stubWith(t, func(c hostCall) (any, error) {
		switch c.params["threadId"] {
		case "active":
			return loadedThread("active", map[string]any{"preview": "Live title",
				"status": map[string]any{"type": "active"}}), nil
		case "unloaded":
			return loadedThread("unloaded", map[string]any{"status": map[string]any{"type": "notLoaded"}}), nil
		case "mismatch":
			return loadedThread("other", map[string]any{"status": map[string]any{"type": "idle"}}), nil
		case "unstated":
			return loadedThread("unstated", map[string]any{"status": nil}), nil
		}
		return nil, errors.New("Native task is unavailable")
	})
	metadata := NewNativeMetadata(host)
	runtime, err := metadata.ThreadRuntime("active")
	if err != nil || runtime.Status != "active" {
		t.Fatalf("runtime = %+v, err = %v", runtime, err)
	}
	if runtime.Title == nil || *runtime.Title != "Live title" {
		t.Fatalf("title = %v", runtime.Title)
	}
	// A thread the host does not hold still answers, and the caller decides that
	// notLoaded is not a live status.
	if runtime, err := metadata.ThreadRuntime("unloaded"); err != nil || runtime.Status != "notLoaded" {
		t.Fatalf("unloaded runtime = %+v, err = %v", runtime, err)
	}
	if _, err := metadata.ThreadRuntime("mismatch"); err == nil {
		t.Fatal("A mismatched identity was accepted")
	}
	if _, err := metadata.ThreadRuntime("unstated"); err == nil {
		t.Fatal("A missing status was accepted")
	}
	if _, err := metadata.ThreadRuntime("unavailable"); err == nil {
		t.Fatal("A native failure was accepted")
	}
}
