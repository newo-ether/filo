package service

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

func TestNativeSessionCatalogSecondsAreAndroidLongs(t *testing.T) {
	var h harnessSession
	var oc openCodeSession
	var ag gravityRow
	h.SessionID, oc.ID, ag.id = "a", "b", "c"
	h.UpdatedAt = 1731001222456
	oc.Time.Updated = h.UpdatedAt
	ag.LastModifiedTime = time.UnixMilli(h.UpdatedAt)
	for _, v := range []protocol.Session{h.session(), oc.session(), ag.session()} {
		data, err := json.Marshal(v)
		var item struct{ UpdatedAt int64 }
		if err != nil || json.Unmarshal(data, &item) != nil || item.UpdatedAt != h.UpdatedAt/1000 {
			t.Errorf("invalid session seconds for %s: %s", v.ID, data)
		}
	}
}

func TestNativeOwnersExposeOnlySelectedClients(t *testing.T) {
	root := t.TempDir()
	for _, key := range []string{"USERPROFILE", "HOME", "LOCALAPPDATA", "XDG_DATA_HOME", "XDG_STATE_HOME"} {
		t.Setenv(key, root)
	}
	ids := []string{"agora-desktop", "antigravity-cli", "antigravity-desktop", "deepseek-harness", "deepseek-desktop", "opencode", "opencode-desktop"}
	var adapters []Adapter
	for _, id := range ids {
		a := providerAdapter(id, root, nil)
		if sourceProfiles[id].origin == "cli" && a.Capabilities.Create {
			t.Fatal("terminal create grant")
		}
		adapters = append(adapters, a)
	}
	_, base, client := extendedServer(t, ids, adapters)
	for query, version := range map[string]int{"": 1, "?sourceCatalog=2": 2, "?sourceCatalog=unknown": 1} {
		status, body := adapterRequest(t, client, "GET", base+"/v1/info"+query, nil, nil)
		var info infoResponse
		if status != 200 || json.Unmarshal(body, &info) != nil || info.Extensions["sourceCatalog"] != version || len(info.Adapters) != 0 {
			t.Fatalf("invalid projection %d %s", status, body)
		}
		var seen int
		for _, id := range ids {
			if version == 1 && sourceProfiles[id].splitClient {
				continue
			}
			if len(info.Sources) <= seen {
				t.Fatal("missing source")
			}
			d := info.Sources[seen]
			if d.ID != id || d.State == "connected" || d.Capabilities.History || d.Capabilities.IdleSend || d.Capabilities.Models {
				t.Fatal("scope or ordering mismatch", d)
			}
			seen++
		}
		if len(info.Sources) != seen {
			t.Fatal("unexpected additional clients")
		}
	}
}

func TestGravityApprovalBindsToRequestedOperation(t *testing.T) {
	row := gravityRow{id: "test"}
	row.StepCount = 6
	row.TrajectoryID = "seq"
	var step gravityStep
	err := json.Unmarshal([]byte(`{"type":"CORTEX_STEP_TYPE_GENERIC","status":"CORTEX_STEP_STATUS_WAITING",
 "metadata":{"executionId":"turn","sourceTrajectoryStepInfo":{"trajectoryId":"seq","stepIndex":5,"cascadeId":"test"},
 "toolCall":{"id":"tool","name":"run_command","argumentsJson":"{\"CommandLine\":\"echo a\"}"}},
 "requestedInteraction":{"permission":{"resource":{"action":"command","target":"echo a"},"shellName":"powershell"}}}`), &step)
	if err != nil {
		t.Fatal(err)
	}
	pending := func() *protocol.Question { q, _ := row.pending([]gravityStep{step}); return q }
	q := pending()
	if q == nil || q.Approval != "commandExecution" || q.Questions[0].Question != "echo a" {
		t.Fatal(q)
	}
	step.RequestedInteraction.Permission.Resource.Target = "echo b"
	if pending() != nil {
		t.Fatal("changed approval target")
	}
	step.Metadata.ToolCall.ArgumentsJSON = `{"CommandLine":"echo b"}`
	if pending() == nil || pending().ID == q.ID {
		t.Fatal("unbound approval identity")
	}
	input := map[string]any{"requestId": q.ID, "turnId": q.TurnID, "answers": map[string][]string{"decision": {"allow-once"}}}
	if _, err := parseNativeAnswers(input, pending()); err == nil {
		t.Fatal("stale native question accepted")
	}
	step.Metadata.SourceTrajectoryStepInfo.StepIndex = 4
	if pending() != nil {
		t.Fatal("unrelated native step")
	}
}

func TestGravityProjectionBoundsAndFiltersNativeDetails(t *testing.T) {
	data := `{"steps":[{"metadata":{"executionId":"one"},"userInput":{"userResponse":"question","userConfig":{"private":"not-public"}}},{"metadata":{"executionId":"one","toolCall":{"name":"run_command","argumentsJson":"{}"}},"status":"CORTEX_STEP_STATUS_DONE","runCommand":{"exitCode":5}},{"errorMessage":{"error":{"fullError":"not-public","errorCode":403}}},{"userInput":{"userResponse":"past-boundary"}}]}`
	batch := gravitySteps{limit: 3}
	reply := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}
	if err := batch.decode(reply); err != nil {
		t.Fatal(err)
	}
	var page protocol.ConversationPage
	projectGravity(&page, gravityRow{id: "conv"}, 42, batch.items, gravityModelData{})
	b, _ := json.Marshal(page)
	if len(page.Messages) != 3 || !strings.Contains(string(b), "Command returned 5") || !strings.Contains(string(b), "403") || strings.Contains(string(b), "not-public") || strings.Contains(string(b), "past-boundary") {
		t.Fatalf("projection %s", b)
	}
	if !math.IsNaN(float64(page.Messages[0].Timestamp)) {
		t.Fatal("missing native timestamp was synthesized")
	}
}

func TestOpenCodeLiveOnlyRoutes(t *testing.T) {
	owners := terminalOwners([]nativeHost{{pipe: "1", sessionID: "open"}, {pipe: "2", sessionID: "other"}, {pipe: "3", sessionID: "other"}, {pipe: "4", sessionID: ""}})
	if len(owners) != 1 || owners["open"].pipe != "1" {
		t.Fatal("ambiguous route was advertised")
	}
	for _, path := range []string{"session", "session/foo%2fbar", "session/%2e%2e", "session/valid/other", "http://example.test"} {
		if _, err := terminalAction(http.MethodGet, path, "", nil); err == nil {
			t.Fatalf("accepted %s", path)
		}
	}
	for _, id := range []string{"opencode", "deepseek-harness", "antigravity-cli"} {
		prov := providerAdapter(id, t.TempDir(), nil)
		ctx := context.Background()
		if _, _, err := prov.Sessions.(*providerSurface).Create(ctx, "text", "client", protocol.SessionSettings{}); err == nil {
			t.Fatal("created a terminal session", id)
		}
	}
}

func TestProviderProjectionKeepsRunningToolAndFinalResult(t *testing.T) {
	var raw harnessPage
	if err := json.Unmarshal([]byte(`{"records":[
 {"type":"event","event":{"seq":10,"time":1000,"type":"turn/start","data":{"turn":7}}},
 {"type":"event","event":{"seq":11,"time":1010,"type":"user/message","data":{"role":"user","id":"user","content":[{"type":"text","text":"hello"}]}}},
 {"type":"event","event":{"seq":12,"time":1020,"type":"tool/call","data":{"callId":"id","name":"test","arguments":"{}"}}},
 {"type":"event","event":{"seq":13,"time":1030,"type":"tool/result","data":{"message":{"toolCallId":"id","content":[{"type":"text","text":"result"}]}}}},
 {"type":"event","event":{"seq":14,"time":1040,"type":"assistant/message","data":{"message":{"id":"answer","role":"assistant","content":[{"type":"reasoning","text":"private"},{"type":"text","text":"response"}]}}}}
 ]}`), &raw); err != nil {
		t.Fatal(err)
	}
	var page protocol.ConversationPage
	turn, err := projectHarness(&page, raw)
	if err != nil || turn != "7" || len(page.Messages) != 4 {
		t.Fatal(turn, len(page.Messages), err)
	}
	act := page.Messages[1].Activity
	if act == nil || act.State != "succeeded" || act.Result.Value != "result" || act.DurationMs.Value != 10 {
		t.Fatal(act)
	}
	b, _ := json.Marshal(page)
	if strings.Contains(string(b), "private") || page.Messages[2].ID == page.Messages[3].ID {
		t.Fatal("invalid activity projection")
	}
}
