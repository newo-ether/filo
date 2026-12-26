package service

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/newo-ether/filo/internal/protocol"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

const artifactMax = 128 << 20

var artifactTypes = map[string]string{
	".mp4": "video/mp4", ".webm": "video/webm", ".mov": "video/quicktime", ".m4v": "video/mp4",
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".wav": "audio/wav", ".ogg": "audio/ogg", ".flac": "audio/flac",
	".html": "text/html", ".pdf": "application/pdf", ".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".csv":  "text/csv", ".zip": "application/zip",
}

// Only explicit Markdown references in the native workspace are eligible.
// No path from a client is accepted. Relative is private to the user worker.
func workspaceArtifacts(markdown, root string) []protocol.Artifact {
	if !strings.Contains(markdown, "](") || !absoluteLocal(root) || filepath.Dir(root) == root {
		return nil
	}
	doc := markdownParser.Parser().Parse(text.NewReader([]byte(markdown)))
	var out []protocol.Artifact
	seen := map[string]int{}
	_ = ast.Walk(doc, func(n ast.Node, enter bool) (ast.WalkStatus, error) {
		if !enter {
			return ast.WalkContinue, nil
		}
		var dest string
		switch link := n.(type) {
		case *ast.Link:
			dest = string(link.Destination)
		case *ast.Image:
			dest = string(link.Destination)
		default:
			return ast.WalkContinue, nil
		}
		if dest == "" || len(dest) > 4096 || escapesSeparator(dest) {
			return ast.WalkContinue, nil
		}
		var path string
		if abs, ok := LocalImagePath(dest); ok {
			rel, err := filepath.Rel(root, abs)
			if err != nil {
				return ast.WalkContinue, nil
			}
			path = filepath.ToSlash(rel)
		} else {
			uri, err := url.Parse(dest)
			if err != nil || uri.Scheme != "" || uri.Host != "" || uri.Fragment != "" || uri.RawQuery != "" {
				return ast.WalkContinue, nil
			}
			path = uri.Path
		}
		if strings.ContainsAny(path, "\\:\x00\r\n") || !filepath.IsLocal(path) {
			return ast.WalkContinue, nil
		}
		for _, part := range strings.Split(path, "/") {
			if strings.HasPrefix(part, ".") && part != "." {
				return ast.WalkContinue, nil
			}
		}
		rel := filepath.Clean(filepath.FromSlash(path))
		mime := artifactTypes[strings.ToLower(filepath.Ext(rel))]
		name := filepath.Base(rel)
		if mime == "" || len(name) > 240 {
			return ast.WalkContinue, nil
		}
		index, found := seen[rel]
		if !found {
			if len(out) >= 16 {
				return ast.WalkContinue, nil
			}
			index = len(out)
			seen[rel] = index
			out = append(out, protocol.Artifact{Name: name, MIME: mime, Relative: rel})
		}
		// Match the destination already in the answer, never the resolved disk path.
		if _, image := n.(*ast.Image); image && isMediaArtifact(mime) {
			out[index].InlineLink = dest
		}
		return ast.WalkContinue, nil
	})
	return out
}

func isMediaArtifact(mime string) bool {
	return strings.HasPrefix(mime, "audio/") || strings.HasPrefix(mime, "video/")
}

func serveArtifact(w http.ResponseWriter, m protocol.Message, index int) error {
	if index < 0 || index >= len(m.Artifacts) || !absoluteLocal(m.ImageRoot) || m.Role != "assistant" {
		return unavailableImage()
	}
	item := m.Artifacts[index]
	if item.Relative == "" || artifactTypes[strings.ToLower(filepath.Ext(item.Relative))] != item.MIME {
		return unavailableImage()
	}
	file, err := os.OpenInRoot(m.ImageRoot, item.Relative)
	if err != nil {
		return unavailableImage()
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > artifactMax {
		return unavailableImage()
	}
	if item.MIME == "text/html" && info.Size() > 2<<20 {
		return unavailableImage()
	}
	return writeArtifact(w, file, info.Size(), item.MIME)
}
func writeArtifact(w http.ResponseWriter, r io.Reader, size int64, mime string) error {
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", "attachment")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, err := io.CopyN(w, r, size)
	return err
}
