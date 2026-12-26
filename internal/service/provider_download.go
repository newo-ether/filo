package service

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/newo-ether/filo/internal/protocol"
)

type attachmentReader interface {
	ReadAttachment(context.Context, string, string, string, nativeStream) error
}

// The worker provides a reference from the exact projected row. The native
// process rechecks the selected branch before returning any bytes.
func (v *adapterView) nativeAttachment(w http.ResponseWriter, ctx context.Context, key string, m protocol.Message, index *int, file bool) error {
	s, ok := v.Sessions.(*providerSurface)
	if !ok || index == nil || *index < 0 || m.NativeID == "" {
		return unavailableImage()
	}
	p, ok := s.snapshotProvider.(attachmentReader)
	if !ok {
		return unavailableImage()
	}
	var ref, mime string
	if file {
		if *index >= len(m.Artifacts) {
			return unavailableImage()
		}
		a := m.Artifacts[*index]
		ref, mime = a.Reference, a.MIME
		if !revisionPattern.MatchString(ref) || mime == "" ||
			mime != "text/plain" && mime != "application/octet-stream" && artifactTypes[strings.ToLower(filepath.Ext(a.Name))] != mime {
			return unavailableImage()
		}
	} else {
		if *index >= len(m.ImageLinks) {
			return unavailableImage()
		}
		ref = m.ImageLinks[*index]
		if !strings.HasPrefix(ref, "attachment:") || len(ref) > 96 {
			return unavailableImage()
		}
	}
	id, err := v.nativeID(key)
	if err != nil {
		return err
	}
	return p.ReadAttachment(protocol.WithNativeScopeID(ctx, v.scope), id, m.NativeID, ref, func(r io.Reader, size int64) error {
		if err := v.check(ctx); err != nil {
			return err
		}
		if !file {
			return writeIndexedImage(w, r, size, "")
		}
		if size <= 0 || size > artifactMax || mime == "text/html" && size > 2<<20 {
			return unavailableImage()
		}
		return writeArtifact(w, r, size, mime)
	})
}
