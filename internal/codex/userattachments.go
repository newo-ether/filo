package codex

import (
	"encoding/json"
	"github.com/newo-ether/filo/internal/nativejson"
	"path"
	"strings"
)

// User attachment history is display-only. Never open a path supplied by a native turn.
func userAttachmentNames(content any, text string) []string {
	var names []string
	add := func(name string) {
		name = path.Base(strings.ReplaceAll(name, "\\", "/"))
		if name != "." && name != ".." && name != "/" && len(name) <= 512 && len(names) < 64 {
			names = append(names, name)
		}
	}
	if _, suffix, ok := strings.Cut(text, "\n\nAttached files on this computer:\n"); ok && len(suffix) <= 65536 {
		var refs []struct{ Name, Path string }
		if json.Unmarshal([]byte(suffix), &refs) == nil {
			for _, ref := range refs {
				if ref.Name != "" && ref.Path != "" {
					add(ref.Name)
				}
			}
		}
	}
	parts, _ := content.([]any)
	for _, part := range parts {
		p, ok := asMap(part)
		if !ok {
			continue
		}
		switch nativejson.Text(p["type"]) {
		case "localImage", "local_image":
			add(nativejson.Text(p["path"]))
		case "image", "input_image":
			add("image")
		}
	}
	return names
}
