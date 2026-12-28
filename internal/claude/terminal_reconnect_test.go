package claude

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTerminalReconnectBeforeLifecycleMetadata(t *testing.T) {
	for _, scenario := range []string{"same terminal", "other cwd", "desktop", "another session", "copied transcript", "partial row", "sidechain", "cancelled lookup", "wrong source"} {
		t.Run(scenario, func(t *testing.T) {
			a, old, path := transcriptFixture(t, "terminal", 1)
			cwd := t.TempDir()
			var row map[string]any
			if err := json.Unmarshal([]byte(transcriptFixtureRow(0, "terminal")), &row); err != nil {
				t.Fatal(err)
			}
			row["cwd"] = cwd
			switch scenario {
			case "other cwd":
				row["cwd"] = t.TempDir()
			case "desktop":
				row["entrypoint"] = "claude-desktop-3p"
			case "another session":
				row["sessionId"] = fixtureOther
			case "sidechain":
				row["isSidechain"] = true
			case "wrong source":
				delete(row, "entrypoint")
			}
			data, err := json.Marshal(row)
			if err != nil {
				t.Fatal(err)
			}
			if scenario != "partial row" {
				data = append(data, '\n')
				data = append(data, `{"unfinished":`...)
			}
			if err = os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			if scenario == "copied transcript" {
				other := filepath.Join(filepath.Dir(filepath.Dir(path)), "other", filepath.Base(path))
				if err = os.Mkdir(filepath.Dir(other), 0700); err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(other, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			status, response := bridgeCall(t, a, "register", registerRequest{SessionID: fixtureSession,
				Instance: "test-instance", Origin: "terminal", Cwd: cwd, Version: "fixture"})
			if status != http.StatusOK || old == response.Nonce {
				t.Fatal("expected new binding")
			}
			if scenario == "cancelled lookup" {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				a.discoverTerminalTranscript(ctx, fixtureSession)
				if r := a.registrations[fixtureSession]; r.transcript != "" || r.transcriptProbed {
					t.Fatal("cancelled lookup changed registration")
				}
			}
			ctx := context.Background()
			page, err := a.Read(ctx, fixtureSession, "", true, nil)
			if err != nil {
				t.Fatal(err)
			}
			want := scenario == "same terminal" || scenario == "cancelled lookup"
			if want != (len(page.Messages) == 1) || want && !strings.Contains(string(page.Messages[0].Text), "native row 0") {
				t.Fatalf("recovered %d rows for %s", len(page.Messages), scenario)
			}
			if page.Runtime.Status != "unknown" || page.Access.Binding != response.Nonce ||
				page.Access.Capabilities.IdleSend || page.Access.Capabilities.Stop || page.Access.Capabilities.Controls.Answer {
				t.Fatal("history granted native control or changed runtime")
			}
			bridgeCall(t, a, "revoke", envelope{SessionID: fixtureSession, Nonce: response.Nonce})
			if _, err = a.Read(ctx, fixtureSession, "", true, nil); err == nil {
				t.Fatal("transcript resurrected an offline terminal")
			}
		})
	}
}
