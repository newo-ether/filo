package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/newo-ether/filo/internal/protocol"
)

const bodyScanPages = 16

type bodyPage struct {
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
	Native string
	Anchor string
	Grant  string
	Recent []string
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
	page, err := v.readBodies(r.Context(), id, roles, limit, q.Get("cursor"))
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
	body := protocol.Message{MessageIdentity: protocol.MessageIdentity{ID: m.ID, Role: m.Role, TextContinues: m.TextContinues}, Text: m.Text}
	if m.NativeID != "" && m.TextContinues.Value {
		body.ID = m.NativeID
	}
	n := 0
	for i := range string(m.Text) {
		if n == 4000 {
			body.Text = m.Text[:i]
			body.TextContinues = protocol.Known(true)
			break
		}
		n++
	}
	return body, true
}

func (v *adapterView) readBodies(ctx context.Context, id, roles string, limit int, token string) (bodyPage, error) {
	var empty bodyPage
	var pos bodyPosition
	kind := "body." + roles
	if token != "" {
		raw, err := v.unseal(kind, id, token)
		if err != nil {
			return empty, err
		}
		if json.Unmarshal([]byte(raw), &pos) != nil {
			return empty, sourceAccessChanged()
		}
	}
	out := bodyPage{Messages: []protocol.Message{}, Queued: []protocol.QueuedInput{}, BodyRoles: roles}
	size := 2
	seen := map[string]bool{}
	more := false
scan:
	for i := 0; i < bodyScanPages; i++ {
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		p, err := v.server.sessions.Read(ctx, v.key(id), pos.Native, false, nil)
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
			m, ok := bodyMessage(p.Messages[j], roles)
			if !ok {
				continue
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
			out.Messages = append(out.Messages, m)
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
