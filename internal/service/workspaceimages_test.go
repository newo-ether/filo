package service

import (
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

func TestWorkspacePreviewLinks(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "work", "frames"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "work", "frames", "0021.png"), pngBytes(t), 0600); err != nil {
		t.Fatal(err)
	}
	const link = "./work/frames/0021.png"
	const text = "看[金盖微距](" + link + ")、[PDF](./manual.pdf) 和 `[sample](./work/no.png)`。"
	m := protocol.Message{ImageRoot: root, Text: text}
	m.Role = "assistant"
	got := presentationMessage(m)
	if len(got.ImageLinks) != 1 || got.ImageLinks[0] != link || string(got.Text) != "看![金盖微距]("+link+")、[PDF](./manual.pdf) 和 `[sample](./work/no.png)`。" {
		t.Fatalf("%+v", got)
	}
	const mixed = "![preview](./shot.jpg)\n\n[download](./shot.jpg)"
	if got := previewWorkspaceLinks(mixed); got != mixed {
		t.Fatalf("duplicate preview: %s", got)
	}
	index := 0
	response, err := serveImage(t, got, &index)
	if err != nil || !bytes.Equal(response.Body.Bytes(), pngBytes(t)) {
		t.Fatalf("preview %v", err)
	}
	got.ImageRoot = ""
	if _, err := serveImage(t, got, &index); err == nil {
		t.Fatal("gateway must not resolve a relative file")
	}
	if bytes.Contains(Marshal(m), []byte(root)) {
		t.Fatal("root disclosed")
	}
	m.Role = "user"
	if len(presentationMessage(m).ImageLinks) != 0 {
		t.Fatal("user text granted a file")
	}
}
func TestWorkspacePreviewScope(t *testing.T) {
	for _, link := range []string{"../private.png", "./%2e%2e/key.jpg", "//host/share.png", "file:///secret.jpg", "https://example.com/foo.png", "D:/secret.jpg", "/absolute.jpg", "other%2f..%2ft.png", "./a.txt", "./foo.png?x=1"} {
		if _, ok := workspaceImagePath(link); ok {
			t.Fatal(link)
		}
	}
	root := t.TempDir()
	if err := os.Symlink(writeFile(t, "outside.png", pngBytes(t)), filepath.Join(root, "escape.png")); err != nil {
		t.Skip("symlinks unavailable")
	}
	index := 0
	if _, err := serveImage(t, protocol.Message{ImageRoot: root, ImageLinks: []string{"./escape.png"}}, &index); err == nil {
		t.Fatal("served link outside root")
	}
}

func TestWorkspaceProviderImagesRequireCurrentRootEvenForAbsoluteLinks(t *testing.T) {
	root := t.TempDir()
	png := pngBytes(t)
	inside, outside := filepath.Join(root, "frame one.png"), filepath.Join(t.TempDir(), "other.png")
	hidden := filepath.Join(root, ".private.png")
	for _, path := range []string{inside, outside, hidden} {
		if err := os.WriteFile(path, png, 0600); err != nil {
			t.Fatal(err)
		}
	}
	escaped := filepath.Join(root, "escape.png")
	linked := os.Symlink(outside, escaped) == nil
	for source, profile := range sourceProfiles {
		if profile.artifacts != workspaceOnly || profile.legacy {
			continue
		}
		v := &adapterView{adapterSurface: &adapterSurface{Adapter: Adapter{ID: source}}}
		check := func(dir, ref string, allow bool) {
			t.Helper()
			w := httptest.NewRecorder()
			m := protocol.Message{ImageRoot: dir, ImageLinks: []string{ref}}
			m.Role = "assistant"
			i := 0
			err := serveScopedImage(w, v, m, &i)
			if (err == nil) != allow || (allow && !bytes.Equal(w.Body.Bytes(), png)) || (!allow && w.Body.Len() > 0) {
				t.Fatalf("unexpected image result %q %q: %v", source, ref, err)
			}
		}
		check(root, "frame%20one.png", true)
		check(root, filepath.ToSlash(inside), true)
		check(root, filepath.ToSlash(hidden), false)
		check(root, filepath.ToSlash(outside), false)
		check("", filepath.ToSlash(inside), false)
		if linked {
			check(root, filepath.ToSlash(escaped), false)
		}
	}
}
