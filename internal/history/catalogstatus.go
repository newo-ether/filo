package history

import (
	"context"
	"database/sql"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

// A crashed writer can leave inProgress behind indefinitely. Bound how long an
// indexed event alone can light up a row. Live Desktop metadata takes precedence.
// These hints never establish a binding, completion identity or write permission.
const catalogActivityWindow = 10 * time.Minute

// Two indexed seeks per row at most. Do not load message bodies or open writers.
// A missing or incompatible index must not break browsing the native catalog.
func populateCatalogStatus(ctx context.Context, home string, rows []protocol.Session) {
	if len(rows) == 0 {
		return
	}
	// Treat empty metadata only as a candidate. If the index is missing,
	// locked or incompatible we cannot exclude an image-only first turn.
	candidates := make([]bool, len(rows))
	for i := range rows {
		candidates[i], rows[i].Draft = rows[i].Draft, false
	}
	db, err := OpenDatabase(ctx, home, History)
	if err != nil {
		return
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return
	}
	defer tx.Rollback()
	now := time.Now()
	for i := range rows {
		var status, turn string
		var started sql.NullInt64
		err := tx.QueryRowContext(ctx, `SELECT status, turn_id, started_at FROM thread_turns
            WHERE thread_id=? ORDER BY rollout_ordinal DESC LIMIT 1`, rows[i].ID).Scan(&status, &turn, &started)
		if err != nil || turn == "" {
			if candidates[i] && err == sql.ErrNoRows {
				// An attachment or tool-only session may have no text preview.
				var exists bool
				if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM thread_items WHERE thread_id=?)", rows[i].ID).Scan(&exists); err == nil && !exists {
					rows[i].Draft = true
				}
			}
			continue
		}
		switch status {
		case "completed", "interrupted", "failed":
			status = "idle"
		case "inProgress":
			last := time.Unix(started.Int64, 0)
			var itemTurn string
			var created int64
			err := tx.QueryRowContext(ctx, `SELECT turn_id,created_at_ms FROM thread_items
                WHERE thread_id=? ORDER BY rollout_ordinal DESC LIMIT 1`, rows[i].ID).Scan(&itemTurn, &created)
			if err == nil && itemTurn == turn && time.UnixMilli(created).After(last) {
				last = time.UnixMilli(created)
			}
			if last.After(now) || now.Sub(last) > catalogActivityWindow {
				continue
			}
			status = "active"
		default:
			continue
		}
		rows[i].Status = protocol.Known(&status)
	}
}
