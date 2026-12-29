package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

func checkActiveInput(t *testing.T, page protocol.ConversationPage, want bool) {
	t.Helper()
	r := page.Runtime
	if r == nil || r.Status != "active" || r.ActiveTurnID == nil ||
		!r.ActiveTurnHasUserMessage.Known || r.ActiveTurnHasUserMessage.Value != want {
		t.Fatalf("active input = %+v, want %t", r, want)
	}
	result, err := ReadConversationPage(t.Context(), &fakeReader{page: page}, "session", "", PageOptions{})
	if err != nil || result.Runtime == nil || result.Runtime.ActiveTurnHasUserMessage.Value != want {
		t.Fatal(result.Runtime, err)
	}
}

func TestHarnessActiveInputWaitsForCurrentTurnUser(t *testing.T) {
	const start = `{"type":"event","event":{"type":"turn/start","data":{"turn":7}}}`
	const user = `{"type":"event","event":{"type":"user/message","data":{"id":"input","role":"user","content":[{"type":"text","text":"question"}]}}}`
	const tool = `{"type":"event","event":{"type":"tool/call","data":{"callId":"tool","name":"tool"}}}`
	const end = `{"type":"event","event":{"type":"turn/end","data":{"turn":6}}}`
	for _, test := range []struct {
		name string
		rows []string
		want bool
	}{
		{"start only", []string{start}, false},
		{"preexisting user", []string{user, end, start}, false},
		{"tool only", []string{start, tool}, false},
		{"foreign source", []string{start, strings.Replace(user, `"role"`, `"source":{"kind":"system"},"role"`, 1)}, false},
		{"user after start", []string{start, user}, true},
		{"user before start", []string{user, start, tool}, true},
		{"explicit other turn", []string{strings.Replace(user, `"role"`, `"turn":6,"role"`, 1), start}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var raw harnessPage
			if err := json.Unmarshal([]byte("["+strings.Join(test.rows, ",")+"]"), &raw.Records); err != nil {
				t.Fatal(err)
			}
			var page protocol.ConversationPage
			turn, err := projectHarness(&page, raw)
			if err != nil || turn != "7" {
				t.Fatal(turn, err)
			}
			row := harnessSession{Running: true, Queue: []harnessMessage{{ID: "queued"}}}
			row.Queue[0].Source.Kind = "user"
			row.runtime(&page, turn, raw)
			if len(page.Queued) != 1 {
				t.Fatal(page.Queued)
			}
			checkActiveInput(t, page, test.want)
		})
	}
}

type codeInputReader struct{ sessionAPI }

func (codeInputReader) request(_ context.Context, path string, _ any, out any) error {
	switch path {
	case "session/s/inbox", "session/s/permission", "session/s/form":
		return json.Unmarshal([]byte(`{"data":[]}`), out)
	}
	return sourceUnsupported()
}

func TestOpenCodeActiveInputDoesNotRelabelPriorPrompt(t *testing.T) {
	var row openCodeSession
	row.ID = "s"
	row.Time.Idle, row.Time.Busy = 80, 100
	provider := openCodeProvider{codeInputReader{}}
	for _, test := range []struct {
		rows string
		want bool
	}{
		{`[]`, false},
		{`[{"id":"old","type":"user","time":{"created":70}}]`, false},
		{`[{"id":"done","type":"idle"},{"id":"old","type":"user","time":{"created":90}}]`, false},
		{`[{"id":"new","type":"user","time":{"created":95}},{"id":"done","type":"idle"}]`, true},
	} {
		var rows []openCodeMessage
		if err := json.Unmarshal([]byte(test.rows), &rows); err != nil {
			t.Fatal(err)
		}
		var page protocol.ConversationPage
		if err := projectOpenCode(&page, rows); err != nil {
			t.Fatal(err)
		}
		if err := provider.live(t.Context(), &page, row, rows); err != nil {
			t.Fatal(err)
		}
		checkActiveInput(t, page, test.want)
	}
}

func TestGravityActiveInputRequiresMatchingUserStep(t *testing.T) {
	const tail = `{"metadata":{"executionId":"current"},"plannerResponse":{"response":"answer"}}`
	for _, turn := range []string{"", "prior", "current"} {
		input := ""
		if turn != "" {
			input = `{"metadata":{"executionId":"` + turn + `"},"userInput":{"userResponse":"prompt"}},`
		}
		var steps []gravityStep
		if err := json.Unmarshal([]byte("["+input+tail+"]"), &steps); err != nil {
			t.Fatal(err)
		}
		r := gravityRow{id: "session"}
		r.StepCount, r.Status = len(steps), "CASCADE_RUN_STATUS_RUNNING"
		var page protocol.ConversationPage
		projectGravity(&page, r, 0, steps, gravityModelData{})
		page.Runtime = (&gravityProvider{}).runtime(t.Context(), r, steps, gravityModelData{})
		projectActiveInput(page.Runtime, page.Messages)
		checkActiveInput(t, page, turn == "current")
	}
}
