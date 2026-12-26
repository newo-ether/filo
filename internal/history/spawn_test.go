package history

import (
	"github.com/newo-ether/filo/internal/protocol"
	"testing"
)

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
