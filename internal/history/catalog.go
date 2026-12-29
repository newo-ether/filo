package history

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/newo-ether/filo/internal/nativejson"
	"github.com/newo-ether/filo/internal/protocol"
)

// NativeReader reads paged history through an already verified, read-only native
// connection. The selected home must match the connection's native store.
type NativeReader func(context.Context, string, string, string, bool, []string) (protocol.ConversationPage, error)

// NativeHistory resolves one selected original account per read. It cannot
// acquire an owner or mutate a native database.
type NativeHistory struct {
	home   func(context.Context) (string, error)
	native NativeReader
}

func NewNativeHistory(home func(context.Context) (string, error), native ...NativeReader) *NativeHistory {
	reader := &NativeHistory{home: home}
	if len(native) > 0 {
		reader.native = native[0]
	}
	return reader
}

func (history *NativeHistory) List(ctx context.Context, cursor string) (protocol.SessionPage, error) {
	page := protocol.SessionPage{Sessions: make([]protocol.Session, 0)}
	fields, err := decodeCursor("list", cursor)
	if err != nil {
		return page, err
	}
	query := "SELECT id,COALESCE(NULLIF(name,''),title,''),cwd,updated_at FROM threads WHERE archived=0 "
	var args []any
	if fields != nil {
		at, atOK := safeInteger(fields["at"])
		id, idOK := nativejson.AsText(fields["id"])
		if !atOK || !idOK {
			return page, errors.New("Invalid native list cursor")
		}
		query += "AND (updated_at < ? OR (updated_at = ? AND id < ?)) "
		args = []any{at, at, id}
	}
	home, err := history.home(ctx)
	if err != nil {
		return page, err
	}
	db, err := OpenDatabase(ctx, home, Catalog)
	if err != nil {
		return page, err
	}
	defer db.Close()
	columns, err := tableColumns(ctx, db, "threads")
	if err != nil {
		return page, err
	}
	source := "''"
	if columns["source"] {
		source = "COALESCE(substr(source,1,8192),'')"
	}
	// Newer indexes support identifying unused threads without opening a
	// rollout for each row. has_user_event alone is also zero on real chats.
	draft := "0"
	if columns["first_user_message"] && columns["tokens_used"] && columns["preview"] {
		// Null previews and whitespace-only text can precede the first prompt.
		// Never suppress a candidate without checking both native indexes.
		draft = "CASE WHEN tokens_used=0 AND trim(coalesce(first_user_message,''),char(9,10,13,32))='' AND trim(coalesce(preview,''),char(9,10,13,32))=''"
		if columns["has_user_event"] {
			draft += " AND has_user_event=0"
		}
		draft += " THEN 1 ELSE 0 END"
	}
	query = strings.Replace(query, "updated_at FROM", "updated_at,"+source+","+draft+" FROM", 1)
	rows, err := db.QueryContext(ctx, query+"ORDER BY updated_at DESC,id DESC LIMIT 31", args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	var lastAt int64
	for rows.Next() {
		var session protocol.Session
		var title, rawSource string
		var at int64
		if err := rows.Scan(&session.ID, &title, &session.Cwd, &at, &rawSource, &session.Draft); err != nil {
			return page, err
		}
		if len(page.Sessions) == 30 {
			last := page.Sessions[29]
			next := encodeCursor("list", struct {
				At int64  `json:"at"`
				ID string `json:"id"`
			}{lastAt, last.ID})
			page.NextCursor = &next
			break
		}
		projectSpawn(&session, rawSource)
		session.Title = protocol.Text(title)
		session.UpdatedAt = float64(at)
		session.Status = protocol.Known[*string](nil)
		page.Sessions = append(page.Sessions, session)
		lastAt = at
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	populateCatalogStatus(ctx, home, page.Sessions)
	return page, ctx.Err()
}

func projectSpawn(session *protocol.Session, source string) {
	var origin struct {
		Subagent struct {
			Spawn struct {
				Parent string `json:"parent_thread_id"`
				Name   string `json:"agent_nickname"`
				Role   string `json:"agent_role"`
			} `json:"thread_spawn"`
		} `json:"subagent"`
	}
	if json.Unmarshal([]byte(source), &origin) != nil {
		return
	}
	spawn := origin.Subagent.Spawn
	if spawn.Parent == "" || spawn.Parent == session.ID || len(spawn.Parent) > 512 {
		return
	}
	session.ParentID = spawn.Parent
	session.AgentName = spawn.Name
	if session.AgentName == "" {
		session.AgentName = spawn.Role
	}
	if session.AgentName == "" {
		session.AgentName = "Agent"
	}
}
