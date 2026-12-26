package service

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"
)

type userImageSource interface {
	serveUserImage(http.ResponseWriter, context.Context, string, PayloadRequest, int, func(context.Context) error) error
}

var _ userImageSource = (*desktopUserSource)(nil)

// An indexed user or assistant image is read by the selected user's worker, never by
// SYSTEM. Only forward the message identity already validated by the gateway.
// Neither the caller nor the serialized page supplies a filesystem path.
func (source *userSource) serveUserImage(w http.ResponseWriter, ctx context.Context, id string, ref PayloadRequest, index int, check func(context.Context) error) error {
	return source.serveIndexed(w, ctx, id, ref, index, check, "")
}

func (source *userSource) serveIndexed(w http.ResponseWriter, ctx context.Context, id string, ref PayloadRequest, index int, check func(context.Context) error, artifact string) error {
	worker := source.worker
	if err := worker.live(); err != nil {
		return err
	}
	auth, err := worker.authorization(ctx)
	if err != nil {
		return err
	}
	query := url.Values{}
	if artifact != "" {
		query.Set("artifact", "true")
	}
	query.Set("messages", string(Marshal([]any{map[string]any{"id": ref.ID, "revision": ref.Revision, "imageIndex": index}})))
	ctx, cancel := context.WithTimeout(ctx, worker.timeouts.Read)
	defer cancel()
	path := source.path("sessions/" + url.PathEscape(id) + "/image")
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, worker.url+path+"?"+query.Encode(), nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", auth)
	response, err := worker.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	size := response.ContentLength
	if artifact != "" {
		if response.StatusCode != http.StatusOK || size <= 0 || size > artifactMax || response.Header.Get("Content-Type") != artifact {
			return unavailableImage()
		}
		if err := check(ctx); err != nil {
			return err
		}
		return writeArtifact(w, response.Body, size, artifact)
	}
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") == "" {
		return unavailableImage()
	}
	if err := check(ctx); err != nil {
		return err
	}
	return writeIndexedImage(w, response.Body, size, response.Header.Get("Content-Type"))
}

func writeIndexedImage(w http.ResponseWriter, r io.Reader, size int64, declared string) error {
	if size < 12 || size > MaxImageBytes {
		return unavailableImage()
	}
	var header [12]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return unavailableImage()
	}
	mime := imageMIME(header[:])
	if mime == "" || declared != "" && mime != declared {
		return unavailableImage()
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if _, err := w.Write(header[:]); err != nil {
		return err
	}
	_, err := io.CopyN(w, r, size-12)
	return err
}
