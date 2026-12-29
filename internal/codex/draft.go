package codex

import (
	"strings"
	"time"

	"github.com/newo-ether/filo/internal/nativejson"
)

// EmptyThread only probes idle, preview-less threads. A missing preview by
// itself would also match image-only input, workers, and some older owners.
// This probe never resumes a thread or reads the actual items.
func EmptyThread(host hostReader, id string, preview *string, status *string) bool {
	if (preview != nil && strings.TrimSpace(*preview) != "") || status == nil || *status != "idle" || id == "" {
		return false
	}
	request := map[string]any{"threadId": id, "limit": 1, "sortDirection": "desc", "itemsView": "summary"}
	var value any
	var err error
	if timed, ok := host.(interface {
		RequestTimeout(string, any, time.Duration) (any, error)
	}); ok {
		value, err = timed.RequestTimeout("thread/turns/list", request, 2*time.Second)
	} else {
		value, err = host.Request("thread/turns/list", request)
	}
	if err != nil {
		return nativeTurnIndexMissing(err, id)
	}
	fields, _ := nativejson.Fields(value)
	data, ok := fields["data"].([]any)
	return ok && data != nil && len(data) == 0 && fields["nextCursor"] == nil
}
