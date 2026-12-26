package history

import (
	"context"
	"database/sql"

	"github.com/newo-ether/filo/internal/protocol"
)

// Only the selected parent's indexed edges are needed. Older schemas omit
// this field so clients can fall back to parent links in their loaded catalog.
func childAgents(ctx context.Context, catalog *sql.DB, parent string) *[]protocol.ChildAgent {
	rows, err := catalog.QueryContext(ctx, `
		SELECT t.id, substr(COALESCE(NULLIF(t.agent_nickname,''), NULLIF(t.agent_role,''), 'Agent'),1,96)
		FROM thread_spawn_edges AS e JOIN threads AS t ON t.id=e.child_thread_id
		WHERE e.parent_thread_id=? AND t.archived=0 AND t.id<>e.parent_thread_id
		ORDER BY t.created_at,t.id LIMIT 256`, parent)
	if err != nil {
		return nil
	}
	defer rows.Close()
	agents := make([]protocol.ChildAgent, 0)
	for rows.Next() {
		var agent protocol.ChildAgent
		if rows.Scan(&agent.ID, &agent.Name) != nil {
			return nil
		}
		if agent.ID != "" && len(agent.ID) <= 512 {
			agents = append(agents, agent)
		}
	}
	if rows.Err() != nil {
		return nil
	}
	return &agents
}
