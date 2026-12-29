package codex

import (
	"errors"
	"fmt"
	"testing"
)

func TestLoadedDraftRequiresIdleAndNativeTurnEvidence(t *testing.T) {
	for _, test := range []struct {
		name, state  string
		preview      any
		result       any
		err          error
		draft, probe bool
	}{
		{"no preview", "idle", nil, map[string]any{"data": []any{}}, nil, true, true},
		{"unmaterialized", "idle", " \n", nil, &RpcError{Message: fmt.Sprintf(nativeUnmaterializedTurns, "new"), Code: f64(-32600)}, true, true},
		{"active", "active", nil, nil, nil, false, false},
		{"preview", "idle", "New Chat", nil, nil, false, false},
		{"image turn", "idle", nil, map[string]any{"data": []any{map[string]any{"id": "one"}}}, nil, false, true},
		{"older page", "idle", nil, map[string]any{"data": []any{}, "nextCursor": "older"}, nil, false, true},
		{"missing index", "idle", nil, nil, errors.New("timeout"), false, true},
		{"malformed", "idle", nil, map[string]any{"data": nil}, nil, false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			probed := false
			host := stubWith(t, func(c hostCall) (any, error) {
				switch c.method {
				case "thread/loaded/list":
					return map[string]any{"data": []any{"new"}}, nil
				case "thread/read":
					return loadedThread("new", map[string]any{"name": "New Chat", "preview": test.preview, "status": map[string]any{"type": test.state}}), nil
				case "thread/turns/list":
					if probed || c.params["threadId"] != "new" || c.params["limit"] != float64(1) || c.params["itemsView"] != "summary" {
						t.Fatal(c.params)
					}
					probed = true
					return test.result, test.err
				}
				t.Fatalf("unexpected call %s", c.method)
				return nil, nil
			})
			rows, err := NewNativeMetadata(host).LoadedThreads()
			if err != nil || len(rows) != 1 || rows[0].Draft != test.draft || probed != test.probe {
				t.Fatal(rows, probed, err)
			}
		})
	}
}
