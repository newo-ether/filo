package service

import (
	"context"
	"errors"

	"github.com/newo-ether/filo/internal/protocol"
)

// AttachmentSource is a session surface that carries raw upload identities
// natively: one create or send hands the identities to the surface instead of
// folding them into text. Only a surface whose native side resolves the
// identities against a real upload store implements it; every other surface
// keeps the legacy fold or the upload wall.
type AttachmentSource interface {
	SessionAPI
	attachmentCommands
}

type attachmentCommands interface {
	CreateWithAttachments(ctx context.Context, text string, ids []string, clientID string,
		settings protocol.SessionSettings) (protocol.Session, protocol.SendReceipt, error)
	SendWithAttachments(ctx context.Context, id, text string, ids []string, clientID string) (protocol.SendReceipt, error)
}

// Snapshot providers opt into the same commands as a legacy session surface.
// Other providers retain the gateway's path reference conversion.
func attachmentCarrier(s SessionAPI) (attachmentCommands, bool) {
	if p, ok := s.(*providerSurface); ok {
		carrier, ok := p.snapshotProvider.(attachmentCommands)
		return carrier, ok && p.caps.Uploads
	}
	carrier, ok := s.(AttachmentSource)
	return carrier, ok
}

// desktopUserSource carries the desktop source's raw upload identities on the
// gateway-to-helper wire. The helper resolves them against its own upload
// store and builds the native input items, so an image reaches the model as an
// image instead of a path reference in prose.
type desktopUserSource struct {
	*userSource
}

func (source *desktopUserSource) CreateWithAttachments(ctx context.Context, text string, ids []string,
	clientID string, settings protocol.SessionSettings) (protocol.Session, protocol.SendReceipt, error) {
	return source.create(ctx, text, ids, clientID, settings)
}

func (source *desktopUserSource) SendWithAttachments(ctx context.Context, id, text string, ids []string,
	clientID string) (protocol.SendReceipt, error) {
	return source.send(ctx, id, text, ids, clientID)
}

var _ AttachmentSource = (*desktopUserSource)(nil)

// uploadIDList parses one attachment identity list. A JSON null and an empty
// array carry no attachment exactly like a missing key; only a populated array
// of raw identities is an actual attachment request.
func uploadIDList(raw any) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, errors.New("Invalid attachment identities")
	}
	if len(items) > 16 {
		return nil, errors.New("Invalid attachment identities")
	}
	ids := make([]string, 0, len(items))
	for _, item := range items {
		id, ok := item.(string)
		if !ok {
			return nil, errors.New("Invalid attachment identity")
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// attachmentIDs reads the raw attachment identities one payload carries. It
// leaves the payload untouched, because a surface that folds identities through
// the shared upload store still needs them in place. The second result reports
// whether the gateway-to-helper wire key appeared: a caller that cannot honour
// the identities natively must refuse that key instead of dropping it, so a
// public client can never smuggle raw identities through a plain send.
func attachmentIDs(input map[string]any) (ids []string, wire bool, err error) {
	for _, key := range []string{"attachments", "uploadIds"} {
		raw, present := input[key]
		if !present {
			continue
		}
		if key == "uploadIds" {
			wire = true
		}
		parsed, perr := uploadIDList(raw)
		if perr != nil {
			return nil, wire, perr
		}
		ids = append(ids, parsed...)
	}
	if len(ids) == 0 {
		return nil, wire, nil
	}
	return ids, wire, nil
}

// structuredText validates the text and client identity of a structured
// attachment payload. The legacy fold made blank text valid by appending
// references to it, so a structured send must accept blank text too: there the
// attachments themselves carry the request.
func structuredText(input map[string]any) (string, string, error) {
	text, ok := input["text"].(string)
	clientID, hasClient := input["clientId"].(string)
	if !ok || !hasClient || !uuidPattern.MatchString(clientID) {
		return "", "", errors.New("Expected text and UUID clientId")
	}
	return text, clientID, nil
}
