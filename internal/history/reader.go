package history

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"strings"

	"github.com/newo-ether/filo/internal/protocol"
)

type NativeTaskNotIndexed struct{ TaskID string }

func (err *NativeTaskNotIndexed) Error() string { return "Native task was not found" }

func (history *NativeHistory) Read(ctx context.Context, id, cursor string, activity bool, excludedTurns []string) (protocol.ConversationPage, error) {
	result := protocol.ConversationPage{Messages: make([]protocol.Message, 0), Queued: make([]protocol.QueuedInput, 0)}
	home, err := history.home(ctx)
	if err != nil {
		return result, err
	}
	catalog, err := OpenDatabase(ctx, home, Catalog)
	if err != nil {
		return result, err
	}
	var threadID, path, title string
	var model, effort *string
	err = catalog.QueryRowContext(ctx, "SELECT id,rollout_path,model,reasoning_effort,COALESCE(cwd,''),COALESCE(NULLIF(name,''),title,'') FROM threads WHERE id=?", id).Scan(&threadID, &path, &model, &effort, &result.ImageRoot, &title)
	if err == nil && cursor == "" && activity {
		result.Agents = childAgents(ctx, catalog, id)
	}
	catalog.Close()
	if errors.Is(err, sql.ErrNoRows) {
		return result, &NativeTaskNotIndexed{TaskID: id}
	}
	if err != nil {
		return result, err
	}
	if strings.HasPrefix(cursor, "filo.native.rpc.") {
		if history.native == nil {
			return result, errors.New("Native history reader is unavailable")
		}
		native, err := history.native(ctx, home, id, cursor, activity, excludedTurns)
		native.ImageRoot = result.ImageRoot
		return native, err
	}
	if cursor == "" || strings.HasSuffix(path, ".jsonl.zst") {
		file, openErr := os.Open(path)
		if file != nil {
			file.Close()
		}
		if strings.HasSuffix(path, ".jsonl.zst") || errors.Is(openErr, fs.ErrNotExist) || errors.Is(openErr, fs.ErrPermission) {
			if cursor != "" {
				return result, errors.New("History source changed; reopen this session before paging")
			}
			if history.native == nil {
				return result, errors.New("Native history reader is unavailable")
			}
			native, err := history.native(ctx, home, id, cursor, activity, excludedTurns)
			native.ImageRoot = result.ImageRoot
			native.Agents = result.Agents
			return native, err
		}
		if openErr != nil {
			return result, openErr
		}
	}
	db, err := OpenDatabase(ctx, home, History)
	if err != nil {
		return result, err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	raw := IsRolloutCursor(cursor)
	var after *itemCursor
	if !raw && cursor != IndexedHistoryCursor {
		after, err = decodeItems(id, cursor)
		if err != nil {
			return result, err
		}
	}
	var newestID string
	var newestOrdinal int64
	err = tx.QueryRowContext(ctx, "SELECT item_id,rollout_ordinal FROM thread_items WHERE thread_id=? ORDER BY rollout_ordinal DESC,item_id DESC LIMIT 1", id).Scan(&newestID, &newestOrdinal)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	boundary := IndexedHistoryCursor
	if err == nil {
		boundary = encodeCursor("items", itemCursor{id, newestOrdinal, newestID, true})
	}
	var tail *MessagePage
	if cursor == "" || raw {
		tail, err = ReadRolloutPage(ctx, path, id, cursor, newestID, activity, excludedTurns, boundary)
		if err != nil {
			return result, err
		}
	}
	reachesIndex := tail != nil && tail.NextCursor != nil && (*tail.NextCursor == IndexedHistoryCursor || strings.HasPrefix(*tail.NextCursor, nativePrefix+"items."))
	if tail != nil && (len(tail.Messages) > 0 || !reachesIndex) {
		result.Messages, result.NextCursor = tail.Messages, tail.NextCursor
	} else {
		if tail != nil && tail.NextCursor != nil && strings.HasPrefix(*tail.NextCursor, nativePrefix+"items.") {
			after, err = decodeItems(id, *tail.NextCursor)
			if err != nil {
				return result, err
			}
		}
		page, err := readIndexed(ctx, tx, id, after, activity, excludedTurns)
		if err != nil {
			return result, err
		}
		result.Messages, result.NextCursor = page.Messages, page.NextCursor
		if cursor == "" {
			terminal, err := readTerminalError(ctx, tx, id, activity, excludedTurns)
			if err != nil {
				return result, err
			}
			result.Messages = append(result.Messages, terminal...)
		}
	}
	if protocol.IsBodyRead(ctx) {
		result.Runtime, err = ReadRuntime(ctx, path, id, model, effort)
	} else {
		result.Runtime, err = ReadRuntime(ctx, path, id, model, effort, &result.InputReceipts)
	}
	if err != nil {
		return result, err
	}
	nativeTitle := protocol.Text(title)
	result.Runtime.Title = &nativeTitle
	if !protocol.IsBodyRead(ctx) {
		indexedReceipts, err := indexedInputReceipts(ctx, tx, id)
		if err != nil {
			return result, err
		}
		result.InputReceipts = protocol.MergeInputReceipts(indexedReceipts, result.InputReceipts)
	}
	if !result.Runtime.CompletedTurnID.Known {
		if err := indexedCompletion(ctx, tx, id, result.Runtime); err != nil {
			return result, err
		}
	}
	return result, nil
}
