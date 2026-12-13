package codex

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/newo-ether/filo/internal/nativejson"
)

// Text attachment references give display names only. Only typed native image
// items can produce a private image reference for the selected user worker.
func userAttachmentNames(content any, text string) []string {
	names, _, _ := userAttachments(content, text)
	return names
}

func userAttachments(content any, text string) (names, links, paths []string) {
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
			file := nativejson.Text(p["path"])
			slot := len(names)
			add(file)
			if len(names) > slot && filepath.IsAbs(file) && !strings.HasPrefix(file, `\`) && !strings.HasPrefix(file, "//") {
				links = append(links, fmt.Sprintf("attachment:%d:%x", slot, sha256.Sum256([]byte(file))))
				paths = append(paths, file)
			}
		case "image", "input_image":
			add("image")
		}
	}
	return names, links, paths
}
