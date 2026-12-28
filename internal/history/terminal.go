package history

import (
	"context"

	"github.com/newo-ether/filo/internal/protocol"
)

// TerminalRows is a point lookup for a bounded set of proven live writer locks.
// Unknown catalog versions, empty chats, desktop and delegated threads fail closed.
func TerminalRows(ctx context.Context, home string, ids []string) []protocol.Session {
	if len(ids) == 0 || len(ids) > 128 {
		return nil
	}
	db, err := OpenDatabase(ctx, home, Catalog)
	if err != nil {
		return nil
	}
	defer db.Close()
	query, err := db.PrepareContext(ctx, `SELECT id,COALESCE(NULLIF(name,''),title,''),COALESCE(cwd,''),updated_at FROM threads
 WHERE id=? AND archived=0 AND source='cli' AND originator='codex-tui' AND thread_source='user'
 AND agent_path IS NULL AND attached_thread_parent_id IS NULL
 AND (tokens_used>0 OR first_user_message<>'' OR preview<>'' OR has_user_event=1)`)
	if err != nil {
		return nil
	}
	defer query.Close()
	var result []protocol.Session
	for _, id := range ids {
		var row protocol.Session
		var title string
		if query.QueryRowContext(ctx, id).Scan(&row.ID, &title, &row.Cwd, &row.UpdatedAt) == nil && row.ID == id {
			row.Title = protocol.Text(title)
			row.Status = protocol.Known[*string](nil)
			result = append(result, row)
		}
	}
	return result
}
