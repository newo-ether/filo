package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGravityStatusBindsTheSameRequestAsTheVisiblePage(t *testing.T) {
	const waiting = `{"status":"CORTEX_STEP_STATUS_WAITING",
      "metadata":{"executionId":"first-turn","sourceTrajectoryStepInfo":{"trajectoryId":"seq","stepIndex":9,"cascadeId":"chat"},
        "toolCall":{"id":"read","name":"read_file","argumentsJson":"{\"Path\":\"file.txt\"}"}},
      "requestedInteraction":{"permission":{"resource":{"action":"read_file","target":"file.txt"}}}}`
	raw := make([]json.RawMessage, gravityPageSize)
	for i := range raw {
		raw[i] = json.RawMessage(`{}`)
	}
	raw[1] = json.RawMessage(waiting)
	raw[len(raw)-1] = json.RawMessage(`{"metadata":{"executionId":"later-turn"}}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v struct {
			CascadeID  string
			StepOffset int
		}
		if r.URL.Path != "/exa.language_server_pb.LanguageServerService/GetCascadeTrajectorySteps" || json.NewDecoder(r.Body).Decode(&v) != nil || v.CascadeID != "chat" || v.StepOffset != 8 {
			t.Error("unexpected read or wrong page offset")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"steps": raw})
	}))
	defer server.Close()
	r := gravityRow{id: "chat", host: gravityHost{nativePeer: nativePeer{origin: server.URL}, client: server.Client()}}
	r.TrajectoryID = "seq"
	r.Status = "CASCADE_RUN_STATUS_RUNNING"
	r.StepCount = len(raw) + 8
	r.LastUserInputStepIndex = 8
	steps, err := r.activeSteps(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	p := &gravityProvider{}
	runtime := p.runtime(t.Context(), r, steps, gravityModelData{})
	if runtime.Question == nil || runtime.Question.Approval != "fileChange" {
		t.Fatal("page lost parallel approval")
	}
	status, err := r.liveStatus(t.Context())
	if err != nil || status.RequestID != runtime.Question.ID || !status.Approval || status.ActiveTurnID == nil || runtime.ActiveTurnID == nil || *status.ActiveTurnID != *runtime.ActiveTurnID || *status.ActiveTurnID != "first-turn" {
		t.Fatalf("mismatched status: %+v, %v", status, err)
	}
	r.Status = "CASCADE_RUN_STATUS_IDLE"
	server.Close()
	if s, err := r.liveStatus(t.Context()); err != nil || s.RequestID != "" || s.Approval || s.ActiveTurnID != nil {
		t.Fatal("idle status read or retained an old approval")
	}
}
