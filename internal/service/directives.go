package service

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
)

var inlineVisualization = regexp.MustCompile(`^::codex-inline-vis\{file="([^"]+)"(?:[ \t]+threadId="[^"]+")?\}$`)

var browserComplete = regexp.MustCompile(`^::browser-complete\{title=("(?:[^"\\]|\\.)*")\}$`)
var markdownSyntax = regexp.MustCompile(`[\\*_<>{}\[\]()!~|]` + "|`")

// Translate only standalone native directives. Keep examples and unknown
// syntax intact; a directive never authorizes looking up a different thread.
func desktopDirectives(body string) string {
	if !strings.Contains(body, "::codex-") && !strings.Contains(body, "::browser-complete") && !strings.Contains(body, "\ue200visualize") {
		return body
	}
	lines := strings.Split(body, "\n")
	fence := ""
	for i, line := range lines {
		trim := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(trim, fence) && strings.Trim(trim, string(fence[0])) == "" {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t") {
			continue
		}
		if strings.HasPrefix(trim, "```") || strings.HasPrefix(trim, "~~~") {
			fence = trim[:len(trim)-len(strings.TrimLeft(trim, string(trim[0])))]
			continue
		}
		if match := browserComplete.FindStringSubmatch(trim); match != nil {
			var title string
			if json.Unmarshal([]byte(match[1]), &title) == nil && len(title) <= 1024 && !strings.ContainsAny(title, "\r\n\x00") && strings.TrimSpace(title) != "" {
				lines[i] = "✓ " + markdownSyntax.ReplaceAllString(strings.TrimSpace(title), `\$0`)
			}
			continue
		}
		if trim == "::codex-realtime-inline{}" {
			lines[i] = ""
			continue
		}
		path := ""
		if match := inlineVisualization.FindStringSubmatch(trim); match != nil {
			path = match[1]
		}
		if strings.HasPrefix(trim, "\ue200visualize\ue202") && strings.HasSuffix(trim, "\ue201") {
			var vis struct {
				Path string `json:"path"`
			}
			if json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(trim, "\ue200visualize\ue202"), "\ue201")), &vis) == nil {
				path = vis.Path
			}
		}
		path = strings.ReplaceAll(path, "\\", "/")
		if path == "" || strings.ContainsAny(path, "<>[]\r\n\x00") || strings.ToLower(filepath.Ext(path)) != ".html" {
			continue
		}
		lines[i] = "[" + filepath.Base(path) + "](<" + path + ">)"
	}
	return strings.Join(lines, "\n")
}
