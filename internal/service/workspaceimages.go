package service

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/newo-ether/filo/internal/protocol"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// Windows Codex catalogs use an extended drive prefix. Do not admit
// extended UNC paths or device namespaces.
func workspaceRoot(path string) string {
	if runtime.GOOS == "windows" && strings.HasPrefix(path, "\\\\?\\") && len(path) >= 7 && isDriveLetter(path[4]) && path[5] == ':' && path[6] == '\\' {
		return path[4:]
	}
	return path
}

// Only image files relative to the native thread's own workspace qualify.
// The eventual open uses os.OpenInRoot to enforce containment across symlinks.
func workspaceImagePath(link string) (string, bool) {
	parsed, err := url.Parse(link)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" || parsed.RawQuery != "" || parsed.Fragment != "" || escapesSeparator(link) {
		return "", false
	}
	path := parsed.Path
	if strings.ContainsAny(path, "\\:\x00") || !filepath.IsLocal(path) {
		return "", false
	}
	for _, part := range strings.Split(path, "/") {
		if part == ".." {
			return "", false
		}
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpeg", ".jpg", ".webp", ".gif":
		return filepath.FromSlash(path), true
	}
	return "", false
}

// Codex often writes [caption](./renders/frame.png). Promote only real,
// simple, inline image-file links. Keep fenced examples and other links intact.
func previewWorkspaceLinks(markdown string) string {
	if !strings.Contains(markdown, "](") {
		return markdown
	}
	source := []byte(markdown)
	document := markdownParser.Parser().Parse(text.NewReader(source))
	shown := make(map[string]bool)
	_ = ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if image, ok := node.(*ast.Image); entering && ok {
			shown[string(image.Destination)] = true
		}
		return ast.WalkContinue, nil
	})
	var result strings.Builder
	last := 0
	_ = ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if _, ok := node.(*ast.Image); ok {
			return ast.WalkSkipChildren, nil
		}
		link, ok := node.(*ast.Link)
		if !ok || link.ChildCount() != 1 || shown[string(link.Destination)] {
			return ast.WalkContinue, nil
		}
		if _, ok := workspaceImagePath(string(link.Destination)); !ok {
			return ast.WalkContinue, nil
		}
		label, ok := link.FirstChild().(*ast.Text)
		if !ok {
			return ast.WalkContinue, nil
		}
		start := label.Segment.Start - 1
		if start < last || source[start] != '[' || !strings.HasPrefix(markdown[label.Segment.Stop:], "](") {
			return ast.WalkContinue, nil
		}
		result.WriteString(markdown[last:start])
		result.WriteByte('!')
		last = start
		shown[string(link.Destination)] = true
		return ast.WalkContinue, nil
	})
	if result.Len() == 0 {
		return markdown
	}
	result.WriteString(markdown[last:])
	return result.String()
}

// Absolute Markdown destinations produced by a workspace provider must obey
// the same root as relative ones, including after symlink resolution.
func serveScopedImage(w http.ResponseWriter, v *adapterView, m protocol.Message, index *int) error {
	if v == nil || sourceProfiles[v.ID].artifacts != workspaceOnly || sourceProfiles[v.ID].legacy {
		return ServeConversationImage(w, m, index)
	}
	root := filepath.Clean(m.ImageRoot)
	if index == nil || *index < 0 || *index >= len(m.ImageLinks) || m.Role != "assistant" ||
		!absoluteLocal(root) || filepath.Dir(root) == root {
		return unavailableImage()
	}
	link := m.ImageLinks[*index]
	if path, ok := LocalImagePath(link); ok {
		rel, err := filepath.Rel(root, path)
		if err != nil || !filepath.IsLocal(rel) {
			return unavailableImage()
		}
		link = (&url.URL{Path: filepath.ToSlash(rel)}).EscapedPath()
	}
	rel, ok := workspaceImagePath(link)
	if !ok {
		return unavailableImage()
	}
	for _, segment := range strings.Split(filepath.ToSlash(rel), "/") {
		if strings.HasPrefix(segment, ".") && segment != "." {
			return unavailableImage()
		}
	}
	f, err := os.OpenInRoot(root, rel)
	if err != nil {
		return unavailableImage()
	}
	return serveOpenedImage(w, f)
}
