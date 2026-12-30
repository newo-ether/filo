package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/newo-ether/filo/internal/protocol"
)

// The owner checks that this exact manual input is still visible and unclaimed
// in its mailbox. Reading a page first cannot establish that at dispatch time.
type queueRemover interface {
	RemoveQueued(ctx context.Context, id, queueID string) error
}

func queueRemovalAllowed(source string, caps protocol.AdapterCapabilities) bool {
	return source == "agora-desktop" && caps.Live && caps.ActiveSend == "native-steer"
}

// A read-only grant can narrow a native row. Never grant a capability the
// owner omitted or mutate a snapshot shared with another subscriber.
func projectQueuePermissions(source string, access *protocol.SessionAccess, rows []protocol.QueuedInput) []protocol.QueuedInput {
	allowed := access != nil && queueRemovalAllowed(source, access.Capabilities)
	copied := false
	for i, row := range rows {
		if !row.Removable || allowed && opaquePattern.MatchString(row.ID) {
			continue
		}
		if !copied {
			rows = slices.Clone(rows)
			copied = true
		}
		rows[i].Removable = false
	}
	return rows
}

// Reject duplicate identities before a map can collapse them. No attachment
// placeholders or client-supplied turn, text, index or session identity apply.
func readQueueRemoval(r *http.Request) (map[string]any, error) {
	data, err := readBodyBytes(r)
	if err != nil {
		return nil, err
	}
	invalid := errors.New("Expected a queueId and accessBinding")
	d := json.NewDecoder(bytes.NewReader(data))
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return nil, invalid
	}
	input := make(map[string]any, 2)
	for d.More() {
		field, err := d.Token()
		if err != nil || field != "queueId" && field != "accessBinding" {
			return nil, invalid
		}
		key := field.(string)
		var value string
		if input[key] != nil || d.Decode(&value) != nil || value == "" ||
			key == "queueId" && !opaquePattern.MatchString(value) {
			return nil, invalid
		}
		input[key] = value
	}
	if end, err := d.Token(); err != nil || end != json.Delim('}') || len(input) != 2 ||
		len(bytes.Trim(data[d.InputOffset():], " \t\n\r")) != 0 {
		return nil, invalid
	}
	return input, nil
}

func (source *userSource) RemoveQueued(ctx context.Context, id, queueID string) error {
	return source.confirmMutation(ctx, id, "queue-remove", map[string]any{"queueId": queueID}, "accepted")
}

func (s *providerSurface) RemoveQueued(ctx context.Context, id, queueID string) error {
	p, ok := s.snapshotProvider.(queueRemover)
	if !ok {
		return sourceUnsupported()
	}
	if err := p.RemoveQueued(ctx, id, queueID); err != nil {
		return err
	}
	s.changed(id)
	return nil
}
