package codex

import "testing"

func TestUnfinishedCompactCannotOutliveTurn(t *testing.T) {
	for status, want := range map[string]string{"completed": "failed", "failed": "failed", "interrupted": "stopped", "inProgress": "running", "": "running"} {
		items := []map[string]any{
			{"type": "contextCompaction", "id": "success"},
			{"type": "contextCompaction", "id": "complete", "completed": true},
			{"type": "contextCompaction", "id": "pending", "completed": false},
			{"type": "contextCompaction", "id": "pending2", "status": "inProgress"},
			{"type": "contextCompaction", "id": "stop", "status": "interrupted", "completed": false},
			{"type": "contextCompaction", "id": "error", "status": "failed", "completed": false},
		}
		messages := ProjectMessages([]NativeTurn{{ID: "t", Status: status, Items: items}}, true)
		for i, state := range []string{"completed", "completed", want, want, "stopped", "failed"} {
			if len(messages) <= i || messages[i].Compaction != state || messages[i].ID != items[i]["id"] {
				t.Fatalf("%q %d: %+v", status, i, messages)
			}
		}
	}
}

func TestLiveCompactFinishesWithoutItemCompletionAndKeepsNativeSuccess(t *testing.T) {
	a, send := taskActivityFixture()
	id := "turn"
	item := map[string]any{"type": "contextCompaction", "id": "c"}
	send("item/started", map[string]any{"item": item})
	history := ProjectMessages([]NativeTurn{{ID: id, Items: []map[string]any{item}}}, true)
	if got := a.Merge(history, &id, true, false); len(got) != 1 || got[0].Compaction != "completed" {
		t.Fatalf("reverted native completion %+v", got)
	}
	send("turn/completed", map[string]any{"turn": map[string]any{"id": id, "status": "interrupted"}})
	if got := a.Merge(nil, &id, true, true); len(got) != 1 || got[0].Compaction != "stopped" {
		t.Fatalf("unfinished %+v", got)
	}
	history[0].Compaction = "running"
	if got := a.Merge(history, &id, true, true); len(got) != 1 || got[0].Compaction != "stopped" {
		t.Fatalf("stale start %+v", got)
	}
}
