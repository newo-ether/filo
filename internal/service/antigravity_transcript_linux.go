package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/newo-ether/filo/internal/protocol"
)

// Only fields that have a public timeline representation are decoded.
type gravityLogRecord struct {
	Type, Source, Status, Model, Content string
	Index                                *int      `json:"step_index"`
	Created                              time.Time `json:"created_at"`
	Input                                *int64    `json:"input_tokens"`
	Output                               *int64    `json:"output_tokens"`
	Cached                               *int64    `json:"cache_read_tokens"`
	Calls                                []struct {
		Name string
		Args map[string]string
	} `json:"tool_calls"`
}

func (r gravityLogRecord) prompt() string {
	if r.Source != "USER_EXPLICIT" || r.Type != "USER_INPUT" || r.Status != "DONE" {
		return ""
	}
	v, ok := strings.CutPrefix(r.Content, "<USER_REQUEST>")
	if !ok {
		return ""
	}
	v, _, ok = strings.Cut(v, "</USER_REQUEST>")
	if !ok {
		return ""
	}
	return strings.TrimSpace(v)
}

func gravityTranscriptTitle(f *os.File) string {
	scan := bufio.NewScanner(io.LimitReader(f, 128<<10))
	scan.Buffer(nil, 128<<10)
	for i := 0; i < 16 && scan.Scan(); i++ {
		var r gravityLogRecord
		if json.Unmarshal(scan.Bytes(), &r) != nil {
			break
		}
		if v := r.prompt(); v != "" {
			if utf8.RuneCountInString(v) > 120 {
				v = string([]rune(v)[:119]) + "…"
			}
			return v
		}
	}
	return ""
}

// Use byte boundaries, so later appends cannot move an older page. An
// in-progress trailing record becomes visible on the next live refresh.
func transcriptWindow(f *os.File, key, cursor string) (int64, []gravityLogRecord, error) {
	info, err := f.Stat()
	if err != nil {
		return 0, nil, err
	}
	end := info.Size()
	if cursor != "" {
		id, off, ok := strings.Cut(cursor, "/")
		n, e := strconv.ParseInt(off, 10, 64)
		if !ok || id != key || e != nil || n <= 0 || n > end {
			return 0, nil, sourceAccessChanged()
		}
		end = n
	}
	start := max(int64(0), end-(4<<20))
	data := make([]byte, int(end-start))
	if _, err = f.ReadAt(data, start); err != nil {
		return 0, nil, err
	}
	stop := bytes.LastIndexByte(data, '\n')
	if stop < 0 {
		if cursor == "" && start == 0 {
			return 0, nil, nil
		}
		return 0, nil, sourceAccessChanged()
	}
	if cursor != "" && stop != len(data)-1 {
		return 0, nil, sourceAccessChanged()
	}
	var lines [][]byte
	prev := stop + 1
	for len(lines) < 48 && stop >= 0 {
		left := bytes.LastIndexByte(data[:stop], '\n')
		if left < 0 && start > 0 {
			break
		}
		prev = left + 1
		lines = append(lines, data[prev:stop])
		stop = left
	}
	if len(lines) == 0 {
		return 0, nil, sourceUnsupported()
	}
	var rows []gravityLogRecord
	last := -1
	for i := len(lines) - 1; i >= 0; i-- {
		var r gravityLogRecord
		if json.Unmarshal(lines[i], &r) != nil || r.Index == nil || *r.Index <= last || r.Created.IsZero() {
			return 0, nil, sourceUnsupported()
		}
		last = *r.Index
		rows = append(rows, r)
	}
	return start + int64(prev), rows, nil
}

func (r gravityLogRecord) usage() *protocol.MessageTokenUsage {
	for _, v := range []*int64{r.Input, r.Output, r.Cached} {
		if v != nil && (*v < 0 || *v > 1<<40) {
			return nil
		}
	}
	if r.Input == nil || r.Output == nil || r.Cached != nil && *r.Cached > *r.Input {
		return nil
	}
	return &protocol.MessageTokenUsage{InputTokenCount: r.Input, OutputTokenCount: r.Output,
		CachedInputTokenCount: r.Cached, TotalTokenCount: *r.Input + *r.Output}
}

func gravityArguments(args map[string]string) json.RawMessage {
	fields := make(map[string]json.RawMessage, len(args))
	for k, v := range args {
		if json.Valid([]byte(v)) {
			fields[k] = json.RawMessage(v)
		} else {
			fields[k], _ = json.Marshal(v)
		}
	}
	b, _ := json.Marshal(fields)
	return b
}

func projectTerminal(page *protocol.ConversationPage, session string, records []gravityLogRecord) string {
	model, turn := "", ""
	for i, r := range records {
		id := "agy-" + providerIdentity(session, strconv.Itoa(*r.Index))
		at := protocol.Number(r.Created.UnixMilli())
		if input := r.prompt(); input != "" {
			turn = id
			page.Messages = append(page.Messages, protocol.Message{MessageIdentity: protocol.MessageIdentity{
				ID: id, NativeID: id, TurnID: turn, Timestamp: at, Role: "user"}, Text: protocol.Text(input)})
			continue
		}
		if r.Source != "MODEL" || r.Type != "PLANNER_RESPONSE" || r.Status != "DONE" {
			continue
		}
		if len(r.Model) < 256 && r.Model != "" {
			model = r.Model
		}
		var parts []sourcePart
		if r.Content != "" {
			parts = append(parts, sourcePart{Type: "text", Text: r.Content})
		}
		for _, call := range r.Calls {
			if len(parts) > 64 || len(call.Name) > 256 || call.Name == "" {
				continue
			}
			part := sourcePart{Type: "tool", Name: call.Name, Input: gravityArguments(call.Args)}
			// No guessed call/result association for parallel invocations.
			if len(r.Calls) == 1 && i+1 < len(records) {
				next := records[i+1]
				if *next.Index == *r.Index+1 && next.Source == "MODEL" && next.Type == "GENERIC" {
					switch next.Status {
					case "DONE":
						part.Output = next.Content
						part.Status = "succeeded"
					case "ERROR":
						part.Output = next.Content
						part.Status = "failed"
					}
				}
			}
			parts = append(parts, part)
		}
		before := len(page.Messages)
		appendSourceParts(page, id, turn, at, parts)
		if before < len(page.Messages) {
			m := &page.Messages[before]
			m.ModelName = model
			m.TokenUsage = r.usage()
		}
	}
	return model
}

// The standalone transcript has per-request occupancy, but does not
// advertise the model's window. Keep the denominator unknown.
func terminalOccupancy(records []gravityLogRecord) *float64 {
	for i := len(records) - 1; i >= 0; i-- {
		r := records[i]
		if r.Source != "MODEL" || r.Type != "PLANNER_RESPONSE" || r.Status != "DONE" {
			continue
		}
		if u := r.usage(); u != nil {
			total := float64(u.TotalTokenCount)
			if meterNumber(total) {
				return &total
			}
		}
		return nil
	}
	return nil
}

func (t gravityTerminal) page(ctx context.Context, row gravityRow, cursor string) (protocol.ConversationPage, error) {
	var page protocol.ConversationPage
	if err := ctx.Err(); err != nil {
		return page, err
	}
	f, err := t.open()
	if err != nil {
		return page, err
	}
	defer f.Close()
	start, records, err := transcriptWindow(f, t.key, cursor)
	if err != nil {
		return page, err
	}
	if t.key == "" || t.verify(terminalBirth(t.pid)) != t.key {
		return page, sourceAccessChanged()
	}
	if start > 0 {
		next := t.key + "/" + strconv.FormatInt(start, 10)
		page.NextCursor = &next
	}
	model := projectTerminal(&page, row.id, records)
	if cursor == "" {
		title := row.session().Title
		page.Runtime = &protocol.Runtime{Title: &title, Status: "idle", ContextTokens: terminalOccupancy(records)}
		if model != "" {
			page.Runtime.Model = &model
		}
	}
	return page, ctx.Err()
}
