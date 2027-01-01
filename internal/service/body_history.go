package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/newo-ether/filo/internal/protocol"
	"github.com/newo-ether/filo/internal/toolpreview"
)

const bodyScanPages = 16

type bodyPage struct {
	BodySearch  bool                    `json:"bodySearch,omitempty"`
	TextCursors map[string]string       `json:"textCursors,omitempty"`
	Messages    []protocol.Message      `json:"messages"`
	Queued      []protocol.QueuedInput  `json:"queued"`
	Access      *protocol.SessionAccess `json:"access"`
	BodyRoles   string                  `json:"bodyRoles"`
	NextCursor  *string                 `json:"nextCursor"`
	ScanLimited bool                    `json:"scanLimited"`
}

// Native is the start of the page containing the first unread body.
// The anchor is inclusive. Appends may move it to an older native page.
type bodyPosition struct {
	Native   string
	Anchor   string
	Grant    string
	Recent   []string
	Offset   int    `json:",omitempty"`
	Revision string `json:",omitempty"`
}

func bodyKey(value string) string {
	sum := sha256.Sum256([]byte(value))
	return base64.RawURLEncoding.EncodeToString(sum[:16])
}

func (v *adapterView) bodyHistory(w *tracking, r *http.Request, id string) error {
	q := r.URL.Query()
	roles := q.Get("bodyRoles")
	if roles == "assistant,user" {
		roles = "user,assistant"
	}
	invalid := CodexRpcError("Invalid body history options", -32602)
	if len(q["bodyRoles"]) != 1 || (roles != "user" && roles != "assistant" && roles != "user,assistant") ||
		len(q["cursor"]) > 1 || q.Has("includeActivity") || q.Has("includeMetadata") || q.Has("toolDetails") {
		return invalid
	}
	limit := 8
	if q.Has("bodyLimit") {
		n, err := strconv.Atoi(q.Get("bodyLimit"))
		if len(q["bodyLimit"]) != 1 || err != nil || n < 1 || n > 20 {
			return invalid
		}
		limit = n
	}
	query := q.Get("bodyQuery")
	if q.Has("bodyQuery") && (len(q["bodyQuery"]) != 1 || !utf8.ValidString(query) || strings.TrimSpace(query) == "" || utf8.RuneCountInString(query) > 100) {
		return invalid
	}
	page, err := v.scanBodies(r.Context(), id, roles, limit, q.Get("cursor"), query)
	if err != nil {
		return err
	}
	return v.server.respond(w, http.StatusOK, page)
}

// Use the scoped reader before presentation splitting, cache hydration or
// tool previewing. An older private worker may already have split long text.
func bodyMessage(m protocol.Message, roles string) (protocol.Message, bool) {
	if (m.Role != "user" && m.Role != "assistant") || (roles != "user,assistant" && roles != m.Role) ||
		m.Activity != nil || m.Compaction != "" || m.CompactDetail != nil || m.Phase == "commentary" ||
		m.Error.Value || m.ErrorCode != "" || m.TextOffset.Value > 0 || strings.TrimSpace(string(m.Text)) == "" || !hasContent(m) {
		return protocol.Message{}, false
	}
	return m, true
}

// Transport fragments are adjacent and share a native identity. Only a
// complete contiguous sequence can establish a revision for continuation.
func bodySourceRow(rows []protocol.Message, j int) protocol.Message {
	m := rows[j]
	if m.TextOffset.Value != 0 || !m.TextContinues.Value || m.NativeID == "" {
		return m
	}
	var full strings.Builder
	full.WriteString(string(m.Text))
	units := toolpreview.UTF16Len(string(m.Text))
	for _, part := range rows[j+1:] {
		if part.NativeID != m.NativeID || part.TurnID != m.TurnID || part.Role != m.Role || part.TextOffset.Value != units ||
			part.Activity != nil || part.Error.Value || part.Phase != m.Phase || part.Compaction != "" {
			break
		}
		full.WriteString(string(part.Text))
		units += toolpreview.UTF16Len(string(part.Text))
		if !part.TextContinues.Value {
			m.Text = protocol.Text(full.String())
			m.TextContinues = protocol.Known(false)
			return m
		}
	}
	return m
}

func (v *adapterView) bodyChunk(id, kind, key string, pos bodyPosition, m protocol.Message) (protocol.Message, string, error) {
	body := protocol.Message{MessageIdentity: protocol.MessageIdentity{ID: m.ID, Role: m.Role, Timestamp: m.Timestamp, TextContinues: m.TextContinues}}
	if m.Role == "user" && m.ClientID != nil && len(*m.ClientID) <= 256 && len(m.TurnID) <= 1024 {
		body.ClientID = m.ClientID
		body.TurnID = m.TurnID
	}
	if v.Family == "codex" {
		body.Timestamp = protocol.Number(m.BodyCreatedAt)
	}
	text := string(m.Text)
	if pos.Offset < 0 || pos.Offset >= len(text) {
		return body, "", sourceAccessChanged()
	}
	revision := func() string { return bodyKey(key + "\x00" + m.TurnID + "\x00" + string(m.Text)) }
	if pos.Offset > 0 && (m.TextContinues.Value || pos.Revision != revision()) {
		return body, "", sourceAccessChanged()
	}
	text = text[pos.Offset:]
	body.Text = protocol.Text(text)
	n := 0
	for i := range text {
		if n == 4000 {
			body.Text = protocol.Text(text[:i])
			body.TextContinues = protocol.Known(true)
			if !m.TextContinues.Value {
				raw, err := json.Marshal(bodyPosition{Native: pos.Native, Anchor: key, Grant: pos.Grant, Revision: revision(), Offset: pos.Offset + i})
				if err != nil {
					return body, "", err
				}
				token := v.seal(kind, id, string(raw))
				if len(token) <= 24576 {
					return body, token, nil
				}
			}
			break
		}
		n++
	}
	return body, "", nil
}

func (v *adapterView) readBodies(ctx context.Context, id, roles string, limit int, token string) (bodyPage, error) {
	return v.scanBodies(ctx, id, roles, limit, token, "")
}

func bodyExcerpt(m protocol.Message, pattern *regexp.Regexp) (protocol.Message, bool) {
	text := string(m.Text)
	found := pattern.FindStringIndex(text)
	if found == nil {
		return protocol.Message{}, false
	}
	start := found[0]
	for n := 0; n < 70 && start > 0; n++ {
		_, width := utf8.DecodeLastRuneInString(text[:start])
		start -= width
	}
	end := start
	for n := 0; n < 240 && end < len(text); n++ {
		_, width := utf8.DecodeRuneInString(text[end:])
		end += width
	}
	m.Text = protocol.Text(text[start:end])
	m.TextContinues = protocol.Known(start > 0 || end < len(text) || m.TextContinues.Value)
	return m, true
}

func (v *adapterView) scanBodies(ctx context.Context, id, roles string, limit int, token, query string) (bodyPage, error) {
	var empty bodyPage
	var pos bodyPosition
	kind := "body." + roles
	var pattern *regexp.Regexp
	if query != "" {
		kind += ".search." + bodyKey(query)
		var err error
		pattern, err = regexp.Compile("(?i)" + regexp.QuoteMeta(query))
		if err != nil {
			return empty, CodexRpcError("Invalid body query", -32602)
		}
	}
	if token != "" {
		raw, err := v.unseal(kind, id, token)
		if err != nil {
			return empty, err
		}
		if json.Unmarshal([]byte(raw), &pos) != nil {
			return empty, sourceAccessChanged()
		}
	}
	out := bodyPage{Messages: []protocol.Message{}, Queued: []protocol.QueuedInput{}, BodyRoles: roles, BodySearch: query != ""}
	size := 2
	seen := map[string]bool{}
	more := false
scan:
	for i := 0; i < bodyScanPages; i++ {
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		p, err := v.server.sessions.Read(protocol.WithBodyRead(ctx), v.key(id), pos.Native, false, nil)
		if err != nil {
			return empty, err
		}
		if p.Access == nil || !p.Access.Capabilities.History {
			return empty, sourceAccessChanged()
		}
		grant := bodyKey(p.Access.CanonicalSessionRef + "\x00" + p.Access.Binding)
		if pos.Grant != "" && grant != pos.Grant {
			return empty, sourceAccessChanged()
		}
		pos.Grant = grant
		out.Access = p.Access
		for j := len(p.Messages) - 1; j >= 0; j-- {
			m, ok := bodyMessage(bodySourceRow(p.Messages, j), roles)
			if !ok {
				continue
			}
			if pattern != nil {
				m, ok = bodyExcerpt(m, pattern)
				if !ok {
					continue
				}
			}
			if m.ID == "" || seen[m.ID] {
				return empty, sourceAccessChanged()
			}
			seen[m.ID] = true
			key := bodyKey(m.Role + "\x00" + m.ID)
			if pos.Anchor != "" && pos.Anchor != key {
				continue
			}
			pos.Anchor = ""
			m, continuation, err := v.bodyChunk(id, kind, key, pos, m)
			if err != nil {
				return empty, err
			}
			cost := Size(m)
			if len(out.Messages) > 0 {
				cost++
			}
			if len(out.Messages) == limit || size+cost > 32*1024 {
				if len(out.Messages) == 0 {
					return empty, sourceAccessChanged()
				}
				pos.Anchor = key
				more = true
				break scan
			}
			size += cost
			if continuation != "" {
				if out.TextCursors == nil {
					out.TextCursors = map[string]string{}
				}
				out.TextCursors[m.ID] = continuation
			}
			out.Messages = append(out.Messages, m)
			if pos.Offset > 0 {
				more = false
				break scan
			}
		}
		if p.NextCursor == nil {
			if pos.Anchor != "" {
				return empty, sourceAccessChanged()
			}
			more = false
			break
		}
		next := *p.NextCursor
		if next == "" || next == pos.Native || slices.Contains(pos.Recent, bodyKey(next)) {
			return empty, sourceAccessChanged()
		}
		pos.Recent = append(pos.Recent, bodyKey(pos.Native))
		if len(pos.Recent) > 32 {
			pos.Recent = pos.Recent[1:]
		}
		pos.Native = next
		more = true
		if len(out.Messages) == limit {
			break
		}
		out.ScanLimited = i+1 == bodyScanPages
	}
	if err := v.check(ctx); err != nil {
		return empty, err
	}
	if pos.Offset > 0 && len(out.Messages) != 1 {
		return empty, sourceAccessChanged()
	}
	if more {
		raw, err := json.Marshal(pos)
		if err != nil {
			return empty, err
		}
		next := v.seal(kind, id, string(raw))
		if next == token || len(next) > 24576 {
			return empty, sourceAccessChanged()
		}
		out.NextCursor = &next
	}
	slices.Reverse(out.Messages)
	return out, nil
}
