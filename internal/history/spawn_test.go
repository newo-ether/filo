package history

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/newo-ether/filo/internal/protocol"
	"testing"
)

func TestParentHistoryIncludesDirectAgentsBeyondCatalogPage(t *testing.T) {
	f := nativeHistoryFixture(t, 1, 1)
	f.write(t, Catalog, func(db *sql.DB) {
		_, err := db.Exec(`ALTER TABLE threads ADD COLUMN agent_nickname TEXT;
			ALTER TABLE threads ADD COLUMN agent_role TEXT;
			ALTER TABLE threads ADD COLUMN created_at INTEGER;
			CREATE TABLE thread_spawn_edges(parent_thread_id TEXT,child_thread_id TEXT PRIMARY KEY);
			CREATE INDEX agents_by_parent ON thread_spawn_edges(parent_thread_id)`)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 96; i++ {
			parent := "task"
			if i == 94 {
				parent = "child0"
			}
			id := fmt.Sprintf("child%d", i)
			if _, err := db.Exec("INSERT INTO threads(id,agent_nickname,created_at,archived) VALUES(?,?,?,?)",
				id, "Agent "+id, i, i == 95); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("INSERT INTO thread_spawn_edges VALUES(?,?)", parent, id); err != nil {
				t.Fatal(err)
			}
		}
	})
	page := f.read(t, "")
	if page.Agents == nil || len(*page.Agents) != 94 || (*page.Agents)[93].Name != "Agent child93" {
		t.Fatal("missing parent-scoped agents")
	}
	plain, err := f.history.Read(context.Background(), "task", "", false, nil)
	if err != nil || plain.Agents != nil {
		t.Fatal("unexpected agent lookup", err)
	}
}

func TestNativeSpawnRelationship(t *testing.T) {
	row := protocol.Session{ID: "child"}
	projectSpawn(&row, `{"subagent":{"thread_spawn":{"parent_thread_id":"parent","agent_nickname":"Worker"}}}`)
	if row.ParentID != "parent" || row.AgentName != "Worker" {
		t.Fatal(row)
	}
	root := protocol.Session{ID: "parent"}
	projectSpawn(&root, `{"subagent":{"thread_spawn":{"parent_thread_id":"parent"}}}`)
	if root.ParentID != "" {
		t.Fatal("self cycle")
	}
}
