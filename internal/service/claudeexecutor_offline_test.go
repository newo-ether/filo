package service

import (
	"context"
	"encoding/json"
	"github.com/newo-ether/filo/internal/protocol"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestClaudeCodeOmitsExitedTasksFromOlderBroker(t *testing.T) {
	dir := t.TempDir()
	config := claudeBrokerConfig{Token: strings.Repeat("a", 64), Workspace: t.TempDir(), Scope: "fixture"}
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var op claudeBrokerRequest
		if r.Header.Get("Authorization") != "Bearer "+config.Token || json.NewDecoder(r.Body).Decode(&op) != nil {
			t.Error("invalid broker request")
			return
		}
		live := &protocol.SessionAccess{Binding: "active", Capabilities: protocol.AdapterCapabilities{Live: true}}
		closed := &protocol.SessionAccess{Binding: "retired"}
		var response claudeBrokerResponse
		response.TimestampVersion = 1
		switch op.Operation {
		case "list":
			response.Sessions = []protocol.Session{{ID: "active", Access: live}, {ID: "gone", Access: closed}}
			response.Statuses = []protocol.SessionStatus{{ID: "gone", Status: pointerTo("idle")}}
		case "read":
			response.Page = &protocol.ConversationPage{Access: closed}
		default:
			t.Error("unexpected operation", op.Operation)
		}
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer broker.Close()
	if err := SaveExecutorFile(dir, claudeBrokerConfigName, config); err != nil {
		t.Fatal(err)
	}
	if err := SaveExecutorFile(dir, claudeBrokerStateName, claudeBrokerState{URL: broker.URL, PID: os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	s, err := NewClaudeExecutorSessions(ClaudeExecutorOptions{Directory: dir, Workspace: config.Workspace, NativeScopeID: config.Scope})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	p, err := s.List(ctx, "")
	if err != nil || len(p.Sessions) != 1 || p.Sessions[0].ID != "active" {
		t.Fatal(p, err)
	}
	if _, err := s.Read(ctx, "gone", "", true, nil); err == nil {
		t.Fatal("closed broker task exposed history")
	}
	status, err := s.Statuses(ctx, []string{"gone"})
	if err != nil || len(status) != 1 || status[0].Status != nil {
		t.Fatal(status, err)
	}
}
