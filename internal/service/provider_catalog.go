package service

import (
	"sort"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

const providerCatalogLimit = 50

// Order local snapshots before projecting whole seconds to the wire. Preserve
// the native timestamp precision and break ties by native ID.
func sortNativeCatalog[T any](rows []T, key func(*T) (time.Time, string)) {
	sort.Slice(rows, func(i, j int) bool {
		a, id := key(&rows[i])
		b, other := key(&rows[j])
		if a.Equal(b) {
			return id < other
		}
		return a.After(b)
	})
}

// Resolve an inclusive native ID against the provider's original cursor
// domain. A vanished cursor must not restart the catalog at the newest row.
func catalogFrom[T any](rows []T, cursor string, id func(*T) string) ([]T, error) {
	if cursor == "" {
		return rows, nil
	}
	for i := range rows {
		if id(&rows[i]) == cursor {
			return rows[i:], nil
		}
	}
	return nil, sourceAccessChanged()
}

// A parent can be referenced by a child outside the visible window.
func catalogParents[T any](rows []T, parent func(*T) string) map[string]bool {
	ids := make(map[string]bool)
	for i := range rows {
		if id := parent(&rows[i]); id != "" {
			ids[id] = true
		}
	}
	return ids
}

// Only local snapshots create an ID cursor. Test after filtering but before
// projecting the next owner, so hidden rows cost no slots or grants.
func catalogFull(page *protocol.SessionPage, nextID string) bool {
	if len(page.Sessions) < providerCatalogLimit {
		return false
	}
	page.NextCursor = &nextID
	return true
}

func appendCatalogSession(page *protocol.SessionPage, row protocol.Session, status protocol.SessionStatus) {
	page.Sessions = append(page.Sessions, row)
	if status.Status != nil && *status.Status == "active" {
		page.Statuses = append(page.Statuses, status)
	}
}
