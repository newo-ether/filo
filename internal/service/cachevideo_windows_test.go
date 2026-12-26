//go:build windows

package service

import (
	"crypto/sha256"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

func TestBoundCacheVideo(t *testing.T) {
	root := t.TempDir()
	local, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LocalAppData", local)
	data := []byte("fixture")
	name := fmt.Sprintf("received-%x.mp4", sha256.Sum256(data))
	path := filepath.Join(local, "AgoraDesktop", "markdown-media", name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.ToSlash(path)
	project := func(dest string) protocol.Message {
		return presentationMessage(protocol.Message{MessageIdentity: protocol.MessageIdentity{Role: "assistant"}, ImageRoot: root, Text: protocol.Text("[clip](<" + dest + ">)")})
	}
	msg := project(link)
	if len(msg.Artifacts) != 1 || msg.Artifacts[0].InlineLink != link || !msg.Artifacts[0].CacheVideo {
		t.Fatal("missing cache slot")
	}
	w := httptest.NewRecorder()
	if err := serveArtifact(sizedArtifactWriter{w}, msg, 0); err != nil || w.Body.String() != "fixture" || w.Header().Get("Content-Type") != "video/mp4; size=7" {
		t.Fatal("verified video transfer", err)
	}
	for _, dest := range []string{link + ".zip", filepath.ToSlash(filepath.Join(local, name)), link[:len(link)-len(name)] + "clip.mp4", filepath.ToSlash(filepath.Dir(path)) + "/nested/../" + name} {
		if len(project(dest).Artifacts) != 0 {
			t.Fatal("accepted unbound video", dest)
		}
	}
	changed := msg
	changed.Text = "no reference"
	if serveArtifact(httptest.NewRecorder(), changed, 0) == nil {
		t.Fatal("stale reference")
	}
	if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	if serveArtifact(w, msg, 0) == nil || w.Body.Len() != 0 {
		t.Fatal("digest mismatch")
	}
}
