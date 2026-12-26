package service

import (
	"github.com/newo-ether/filo/internal/nativejson"
	"github.com/newo-ether/filo/internal/protocol"
	"strings"
	"time"
)

func startedMessageID(turn map[string]any, client string) string {
	items, _ := turn["items"].([]any)
	for _, raw := range items {
		item, _ := nativejson.Fields(raw)
		if item["type"] == "userMessage" && client != "" && nativejson.Text(item["clientId"]) == client {
			return nativejson.Text(item["id"])
		}
	}
	return ""
}

// Desktop normally invokes its own title model. A bounded first-line title
// avoids launching a second paid turn or copying an attachment path into a title.
func initialTitle(input []any) string {
	for _, raw := range input {
		item, _ := nativejson.Fields(raw)
		if item["type"] != "text" {
			continue
		}
		var value string
		switch v := item["text"].(type) {
		case string:
			value = v
		case protocol.Text:
			value = string(v)
		}
		value, _, _ = strings.Cut(value, "\n\nAttached files on this computer:\n")
		first, _, _ := strings.Cut(strings.TrimSpace(value), "\n")
		first = strings.Join(strings.Fields(first), " ")
		if first == "" || strings.HasPrefix(first, "[") || strings.Contains(first, "\\") || strings.HasPrefix(first, "/") {
			continue
		}
		runes := []rune(first)
		if len(runes) > 64 {
			return string(runes[:63]) + "…"
		}
		return first
	}
	return ""
}
func setInitialTitle(native *nativeTaskSessionsConnection, session *protocol.Session, input []any) {
	title := initialTitle(input)
	if title == "" {
		return
	}
	value, err := native.RequestTimeout("thread/read", map[string]any{"threadId": session.ID, "includeTurns": false}, 1200*time.Millisecond)
	if err != nil {
		return
	}
	fields, _ := nativejson.Fields(value)
	thread, _ := nativejson.Fields(fields["thread"])
	if nativejson.Text(thread["id"]) != session.ID || nativejson.Text(thread["name"]) != "" {
		return
	}
	if _, err = native.RequestTimeout("thread/name/set", map[string]any{"threadId": session.ID, "name": title}, 1200*time.Millisecond); err == nil {
		session.Title = protocol.Text(title)
	}
}
