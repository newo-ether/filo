package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/newo-ether/filo/internal/protocol"
	"github.com/newo-ether/filo/internal/toolpreview"
)

const (
	// MaxResponseBytes bounds one encoded response body.
	MaxResponseBytes = 4 * 1024 * 1024
	// MaxConversationPageBytes bounds one conversation page body, including the
	// metadata reservation the pager keeps free for the enclosing envelope.
	MaxConversationPageBytes = 3 * 1024 * 1024
	maxMessages              = 128
	partCharacters           = 16384
	reservedMetadataBytes    = 16384
	maxCursorUnits           = 8192
	maxAnchorUnits           = 512
)

// ConversationReader exposes paged native reads. excludedTurns is meaningful
// only for readers that do not already exclude their own live turns.
type ConversationReader interface {
	Read(ctx context.Context, id, cursor string, activity bool, excludedTurns []string) (protocol.ConversationPage, error)
}

// PageOptions configures conversation paging.
// Layer names the history cursor namespace ('desktop' when empty).
type PageOptions struct {
	Activity        bool
	Layer           string
	ExcludedTurns   []string
	IncludeMetadata bool
}

// historyCursor decodes filo.page cursors; absent and null fields both yield nil.
type historyCursor struct {
	ID      string  `json:"id"`
	Native  *string `json:"native"`
	Before  *string `json:"before"`
	Through *string `json:"through"`
}

// pageCursorPayload preserves serialized field order for byte-comparable cursors.
type pageCursorPayload struct {
	ID      string  `json:"id"`
	Native  *string `json:"native,omitempty"`
	Before  *string `json:"before,omitempty"`
	Through *string `json:"through,omitempty"`
}

func cursorPrefix(layer string) string {
	if layer == "" {
		layer = "desktop"
	}
	return "filo.page." + layer + "."
}

// A running owner, a queued prompt or a tool step alone cannot establish
// that the user row exists. Preserve positive same-owner evidence when the
// next transport layer splits the original page before that row.
func projectActiveInput(runtime *protocol.Runtime, messages []protocol.Message) {
	hasUser := runtime.ActiveTurnHasUserMessage.Known && runtime.ActiveTurnHasUserMessage.Value
	if !hasUser && runtime.ActiveTurnID != nil && *runtime.ActiveTurnID != "" {
		hasUser = slices.ContainsFunc(messages, func(m protocol.Message) bool {
			return m.Role == "user" && m.TurnID == *runtime.ActiveTurnID
		})
	}
	runtime.ActiveTurnHasUserMessage = protocol.Known(hasUser)
}

// ReadConversationPage pages by native message identity inside large native
// turns without changing stored history.
func ReadConversationPage(ctx context.Context, source ConversationReader, id, cursor string,
	options PageOptions) (protocol.ConversationPage, error) {
	var empty protocol.ConversationPage
	prefix := cursorPrefix(options.Layer)
	nativeCursor := cursor
	var before, through *string
	if strings.HasPrefix(cursor, prefix) {
		decoded, ok := decodeHistoryCursor(cursor, cursor[len(prefix):], id)
		if !ok {
			return empty, CodexRpcError("Invalid history cursor", -32602)
		}
		nativeCursor = ""
		if decoded.Native != nil {
			nativeCursor = *decoded.Native
		}
		before, through = decoded.Before, decoded.Through
	}
	page, err := source.Read(ctx, id, nativeCursor, options.Activity, options.ExcludedTurns)
	if err != nil {
		return empty, err
	}
	// A source may provide a source-bound replay cursor for its initial page.
	// Preserve it through display splitting and nested worker paging.
	if page.PageCursor.Known {
		nativeCursor = page.PageCursor.Value
	}
	if len(options.ExcludedTurns) > 0 {
		excluded := make(map[string]bool, len(options.ExcludedTurns))
		for _, turn := range options.ExcludedTurns {
			excluded[turn] = true
		}
		kept := make([]protocol.Message, 0, len(page.Messages))
		for _, message := range page.Messages {
			if !excluded[message.TurnID] {
				kept = append(kept, message)
			}
		}
		page.Messages = kept
	}
	page.Messages = assignGroupIDs(page.Messages)
	scoped, isScoped := source.(*scopedSessions)
	var sourceID string
	if isScoped {
		sourceID = scoped.view.ID
	}
	page.Queued = projectQueuePermissions(sourceID, page.Access, page.Queued)
	if page.Runtime != nil {
		runtime := *page.Runtime
		settleInterruptedCompactions(page.Messages, runtime)
		runtime.ServiceTierKnown = protocol.Known(runtime.ServiceTier.Known)
		projectActiveInput(&runtime, page.Messages)
		page.Runtime = &runtime
	}
	// Long native text remains fully readable; only its transport is segmented.
	page.Messages = splitTextParts(page.Messages)
	anchorIndex := -1
	if before != nil || through != nil {
		anchor := before
		if anchor == nil {
			anchor = through
		}
		for index, message := range page.Messages {
			if message.ID == *anchor {
				anchorIndex = index
				break
			}
		}
		if anchorIndex < 0 {
			return empty, CodexRpcError("History changed; reopen this session before paging", -32600)
		}
	}
	end := len(page.Messages)
	switch {
	case through != nil:
		end = anchorIndex + 1
	case before != nil:
		end = anchorIndex
	}
	metadata := page
	metadata.Messages = []protocol.Message{}
	if options.IncludeMetadata {
		metadata.Nodes = []protocol.MessageNode{}
	}
	bytes := Size(metadata) + reservedMetadataBytes
	if bytes > MaxConversationPageBytes {
		return empty, errors.New("Conversation metadata exceeds the display limit")
	}
	messages := make([]protocol.Message, 0, maxMessages)
	var nodes []protocol.MessageNode
	if options.IncludeMetadata {
		nodes = make([]protocol.MessageNode, 0, maxMessages)
	}
	start := end
	for start > 0 && len(messages) < maxMessages {
		sourceMessage := page.Messages[start-1]
		if page.ImageRoot != "" {
			sourceMessage.ImageRoot = workspaceRoot(page.ImageRoot)
		}
		message := presentationMessage(sourceMessage)
		if detail := message.CompactDetail; detail != nil && (sourceID != "agora-desktop" || *detail == "" ||
			message.Role != "assistant" || message.Compaction == "" || message.Activity != nil || message.Text != "") {
			message.CompactDetail = nil
		}
		// Only the original Desktop owner can prove the extra cache link.
		if isScoped && sourceProfiles[sourceID].artifacts != workspaceAndVideoCache && len(message.Artifacts) > 0 && sourceMessage.ImageRoot != "" {
			message.Artifacts = slices.DeleteFunc(message.Artifacts, func(a protocol.Artifact) bool { return a.CacheVideo })
		}
		messageBytes := Size(message) + 1
		var node *protocol.MessageNode
		if options.IncludeMetadata {
			projected := MessageNode(message, nil)
			node = &projected
			messageBytes += Size(projected) + 1
		}
		if bytes+messageBytes > MaxConversationPageBytes {
			if len(messages) == 0 {
				return empty, errors.New("A native message exceeds the display limit; view it in Codex")
			}
			break
		}
		messages = append(messages, message)
		if node != nil {
			nodes = append(nodes, *node)
		}
		bytes += messageBytes
		start--
	}
	slicesReverse(messages)
	slicesReverse(nodes)
	result := page
	result.Messages = messages
	result.NextCursor = page.NextCursor
	if start > 0 {
		encoded := encodePageCursor(prefix, pageCursorPayload{ID: id, Native: nativePointer(nativeCursor), Before: &messages[0].ID})
		result.NextCursor = &encoded
	}
	result.PageCursor = page.PageCursor
	if len(messages) > 0 {
		encoded := encodePageCursor(prefix, pageCursorPayload{ID: id, Native: nativePointer(nativeCursor), Through: &messages[len(messages)-1].ID})
		result.PageCursor = protocol.Known(encoded)
	}
	if options.IncludeMetadata {
		result.Nodes = nodes
	}
	return result, nil
}

// EncodeResponse bounds one encoded response body.
func EncodeResponse(value any) (string, error) {
	text := string(Marshal(value))
	if len(text) > MaxResponseBytes {
		return "", errors.New("Filo response exceeds the display limit")
	}
	return text, nil
}

// nativePointer omits empty cursor fields from native requests.
func nativePointer(cursor string) *string {
	if cursor == "" {
		return nil
	}
	return &cursor
}

func decodeHistoryCursor(cursor, encoded, id string) (historyCursor, bool) {
	if toolpreview.UTF16Len(cursor) > maxCursorUnits {
		return historyCursor{}, false
	}
	decoded, ok := decodeBase64URL(encoded)
	if !ok {
		return historyCursor{}, false
	}
	var payload historyCursor
	if err := json.Unmarshal(decoded, &payload); err != nil {
		return historyCursor{}, false
	}
	anchor := payload.Before
	if anchor == nil {
		anchor = payload.Through
	}
	switch {
	case payload.ID != id:
		return historyCursor{}, false
	case anchor == nil || *anchor == "" || toolpreview.UTF16Len(*anchor) > maxAnchorUnits:
		return historyCursor{}, false
	case payload.Before != nil && payload.Through != nil:
		return historyCursor{}, false
	}
	return payload, true
}

func encodePageCursor(prefix string, payload pageCursorPayload) string {
	return prefix + base64.RawURLEncoding.EncodeToString(Marshal(payload))
}

// decodeBase64URL mirrors the leniency of Node's base64url decoder for the
// alphabet and padding while still refusing a corrupt payload.
func decodeBase64URL(value string) ([]byte, bool) {
	normalized := strings.NewReplacer("+", "-", "/", "_").Replace(value)
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(normalized, "="))
	if err != nil {
		return nil, false
	}
	return decoded, true
}

// assignGroupIDs keeps one group identity per turn. User messages reset it and
// explicit native groupIds are preserved. Unset and empty IDs remain distinct.
func assignGroupIDs(messages []protocol.Message) []protocol.Message {
	projected := make([]protocol.Message, 0, len(messages))
	var turn, user, group string
	userSet, groupSet := false, false
	for _, message := range messages {
		if turn != message.TurnID {
			turn, user, group = message.TurnID, "", ""
			userSet, groupSet = false, false
		}
		if message.Compaction != "" {
			message.GroupID = message.ID
			group, groupSet = "remote-after-compact:"+message.ID, true
			projected = append(projected, message)
			continue
		}
		if message.Role == "user" {
			user, userSet, group = message.ID, true, ""
			groupSet = false
			projected = append(projected, message)
			continue
		}
		if !groupSet {
			if message.GroupID != "" {
				group = message.GroupID
			} else {
				group = "remote-group:" + message.TurnID + ":" + groupUser(user, userSet)
			}
			groupSet = true
		}
		message.GroupID = group
		projected = append(projected, message)
	}
	return projected
}

func groupUser(user string, set bool) string {
	if set {
		return user
	}
	return "assistant"
}

// splitTextParts segments oversized text for transport only.
func splitTextParts(messages []protocol.Message) []protocol.Message {
	parts := make([]protocol.Message, 0, len(messages))
	for _, message := range messages {
		text := string(message.Text)
		length := toolpreview.UTF16Len(text)
		if length <= partCharacters {
			parts = append(parts, message)
			continue
		}
		for start := 0; start < length; {
			end := start + partCharacters
			if end > length {
				end = length
			}
			if end < length && splitsSurrogatePair(text, end) {
				end--
			}
			part := message
			if start > 0 {
				part.ID = "filo-part:" + message.ID + ":" + strconv.Itoa(start)
			}
			if message.NativeID != "" {
				part.NativeID = message.NativeID
			} else {
				part.NativeID = message.ID
			}
			offset := message.TextOffset
			if !offset.Known {
				offset = protocol.Known(0)
			}
			part.TextOffset = protocol.Known(offset.Value + start)
			continues := end < length
			if !continues && message.TextContinues.Known {
				continues = message.TextContinues.Value
			}
			part.TextContinues = protocol.Known(continues)
			if continues {
				part.GenerationStatus = ""
				part.Retry = nil
			}
			part.Text = protocol.Text(textRangeUnits(text, start, end))
			parts = append(parts, part)
			start = end
		}
	}
	return parts
}

// textRangeUnits returns the UTF-16 unit range [start,end). Every boundary this
// pager produces already sits on a code point boundary, so both slices are
// literal byte prefixes and the second one can be trimmed by its byte length.
func textRangeUnits(value string, start, end int) string {
	head := toolpreview.SliceUTF16(value, end)
	return head[len(toolpreview.SliceUTF16(value, start)):]
}

// splitsSurrogatePair detects cuts between a high and low surrogate so the cut
// can move back one unit and preserve the pair.
func splitsSurrogatePair(value string, index int) bool {
	last, hasLast := unitAt(value, index-1)
	next, hasNext := unitAt(value, index)
	return hasLast && hasNext && last >= 0xD800 && last <= 0xDBFF && next >= 0xDC00 && next <= 0xDFFF
}

// unitAt mirrors String.prototype.charCodeAt over the WTF-8 string form,
// including preserved lone surrogates.
func unitAt(value string, index int) (uint16, bool) {
	units := 0
	for offset := 0; offset < len(value); {
		width, size := nextUnit(value, offset)
		if units == index {
			return codeUnit(value, offset, width)
		}
		if width == 2 && units+1 == index {
			return lowCodeUnit(value, offset)
		}
		units += width
		offset += size
	}
	return 0, false
}

func codeUnit(value string, offset, width int) (uint16, bool) {
	if width == 1 && isWTF8Unit(value, offset) {
		return uint16(value[offset]&0x0F)<<12 | uint16(value[offset+1]&0x3F)<<6 | uint16(value[offset+2]&0x3F), true
	}
	r, _ := utf8.DecodeRuneInString(value[offset:])
	if r > 0xFFFF {
		high, _ := utf16.EncodeRune(r)
		return uint16(high), true
	}
	return uint16(r), true
}

func lowCodeUnit(value string, offset int) (uint16, bool) {
	r, _ := utf8.DecodeRuneInString(value[offset:])
	_, low := utf16.EncodeRune(r)
	return uint16(low), true
}

// nextUnit counts UTF-16 code units of the WTF-8 string form, where a preserved
// lone surrogate spans three bytes and counts as one unit.
func nextUnit(value string, position int) (int, int) {
	if isWTF8Unit(value, position) {
		return 1, 3
	}
	r, size := utf8.DecodeRuneInString(value[position:])
	if r > 0xFFFF {
		return 2, size
	}
	return 1, size
}

func isWTF8Unit(value string, position int) bool {
	return position+2 < len(value) && value[position] == 0xED &&
		value[position+1] >= 0xA0 && value[position+1] <= 0xBF && value[position+2]&0xC0 == 0x80
}

// presentationMessage attaches parsed image links to an assistant answer and
// bounds tool payload previews. Stored history is never modified.
func presentationMessage(message protocol.Message) protocol.Message {
	if message.Role == "assistant" && message.Activity == nil && !(message.Error.Known && message.Error.Value) {
		// The gateway receives a worker-projected message without its private root.
		if len(message.ImageLinks) != 0 {
			return message
		}
		if absoluteLocal(message.ImageRoot) {
			message.Text = protocol.Text(previewWorkspaceLinks(desktopDirectives(string(message.Text))))
			message.Artifacts = workspaceArtifacts(string(message.Text), message.ImageRoot)
		}
		if links := imageLinks(string(message.Text), absoluteLocal(message.ImageRoot)); len(links) > 0 {
			message.ImageLinks = links
			return message
		}
	}
	if message.Activity != nil && message.Activity.Type == "tool" {
		activity := *message.Activity
		activity.Arguments = preview(activity.Arguments)
		activity.Result = preview(activity.Result)
		for _, value := range []**protocol.Text{&activity.ResultText, &activity.StructuredResult} {
			if *value != nil {
				limited := preview(protocol.Known(**value)).Value
				*value = &limited
			}
		}
		message.Activity = &activity
	}
	return message
}

func preview(value protocol.Optional[protocol.Text]) protocol.Optional[protocol.Text] {
	if !value.Known {
		return protocol.Optional[protocol.Text]{}
	}
	text, _ := toolpreview.ToolPreview(string(value.Value))
	return protocol.Known(protocol.Text(text))
}

// slicesReverse restores native order after a backwards window walk.
func slicesReverse[T any](values []T) {
	for left, right := 0, len(values)-1; left < right; left, right = left+1, right-1 {
		values[left], values[right] = values[right], values[left]
	}
}

// Run after copying/grouping the source rows and before computing revisions.
// Some owners only report a start and an idle runtime after interruption.
// A disconnected read, an unknown state or a standalone active compact has
// no such evidence. Never turn those into a failed operation.
func settleInterruptedCompactions(messages []protocol.Message, runtime protocol.Runtime) {
	ended := runtime.ActiveTurnID == nil && !runtime.Compacting &&
		(runtime.Status == "idle" || runtime.Status == "failed" || runtime.Status == "stopped" || runtime.Status == "interrupted" || runtime.Status == "completed")
	for i := range messages {
		m := &messages[i]
		if m.Compaction != "running" {
			continue
		}
		done := runtime.CompletedTurnID
		if ended || done.Known && done.Value != nil && m.TurnID == *done.Value &&
			(runtime.ActiveTurnID == nil || *runtime.ActiveTurnID != m.TurnID) && !runtime.Compacting {
			m.Compaction = "failed"
		}
	}
}
