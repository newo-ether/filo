package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
	"github.com/newo-ether/filo/internal/uploads"
)

func TestExtendedProvidersThroughWorkerAndGateway(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LOCALAPPDATA", dir)
	t.Setenv("XDG_DATA_HOME", dir)
	native := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/session":
			fmt.Fprint(w, `{"cursor":{},"data":[{"id":"ses_fixture","title":"OpenCode test","time":{"updated":2000}}]}`)
		case "/api/session/ses_fixture/message":
			if r.URL.Query().Get("cursor") == "older" {
				if r.URL.Query().Has("order") {
					t.Error("order with cursor")
				}
				fmt.Fprint(w, `{"cursor":{},"data":[{"type":"user","text":"past","id":"old"}]}`)
				return
			}
			fmt.Fprint(w, `{"cursor":{"next":"older"},"data":[{"type":"assistant","id":"a","content":[{"type":"text","text":"hello"}]},{"type":"user","id":"b","text":"ask"}]}`)
		case "/api/session/list", "/api/session/page":
			var q struct {
				Type, RpcID, Method string
				Payload             struct{ Args map[string]any }
			}
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&q) != nil || q.Type != "client-request" || "/api/"+q.Method != r.URL.Path || q.Payload.Args == nil {
				t.Error("invalid RPC")
				return
			}
			value := `{"items":[{"sessionId":"ses_fixture","updatedAt":2000,"projections":{"values":{"title":"Harness test"}}}]}`
			if q.Method == "session/list" && q.Payload.Args["_request"] == nil {
				t.Error("missing _request")
			}
			if q.Method == "session/page" {
				args, ok := q.Payload.Args["request"].(map[string]any)
				if !ok {
					t.Error("missing request")
					return
				}
				if args["address"].(map[string]any)["sessionId"] != "ses_fixture" {
					t.Error("wrong target")
				}
				if before, ok := args["beforeSeq"]; ok {
					if before != float64(3) || args["throughSeq"] != float64(5) {
						t.Error("lost history cutoff")
					}
					value = `{"cursor":4,"records":[{"type":"event","event":{"type":"user/message","seq":1,"time":1,"data":{"role":"user","id":"z","content":[{"type":"text","text":"past"}]}}}]}`
				} else {
					value = `{"cursor":5,"hasMore":true,"records":[{"type":"event","event":{"type":"user/message","seq":3,"time":1000,"data":{"role":"user","id":"b","content":[{"type":"text","text":"ask"}]}}},{"type":"event","event":{"type":"user/message","seq":4,"time":1000,"data":{"role":"user","source":{"kind":"runtime-context"},"id":"internal","content":[{"type":"text","text":"private context"}]}}},{"type":"event","event":{"type":"assistant/message","seq":5,"time":2000,"data":{"message":{"role":"assistant","id":"a","content":[{"type":"text","text":"hello"}]}}}}]}`
				}
			}
			fmt.Fprintf(w, `{"rpcId":%q,"type":"server-response","result":{"ok":true,"value":%s}}`, q.RpcID, value)
		default:
			t.Errorf("unexpected native request: %s", r.URL.Path)
		}
	}))
	defer native.Close()
	ids := []string{"opencode-desktop", "deepseek-desktop"}
	var private []Adapter
	path := filepath.Join(dir, "Filo", "providers")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		data := fmt.Sprintf(`{"port":%d,"profile":"test"}`, native.Listener.Addr().(*net.TCPAddr).Port)
		if err := os.WriteFile(filepath.Join(path, id+".json"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		private = append(private, providerAdapter(id, dir, nil))
	}
	_, base, client := extendedServer(t, ids, private)
	status, body := adapterRequest(t, client, "GET", base+"/v1/info?sourceCatalog=2", nil, nil)
	var info infoResponse
	if status != 200 || json.Unmarshal(body, &info) != nil || len(info.Sources) != 2 || len(info.Adapters) != 0 || info.Sources[0].NativeScopeID == info.Sources[1].NativeScopeID {
		t.Fatalf("discovery %d %s", status, body)
	}
	for _, id := range ids {
		url := base + "/v1/adapters/" + id + "/sessions"
		status, body = adapterRequest(t, client, "GET", url, nil, nil)
		var rows protocol.SessionPage
		if status != 200 || json.Unmarshal(body, &rows) != nil || len(rows.Sessions) != 1 || rows.Sessions[0].Access == nil || rows.Sessions[0].UpdatedAt != 2 {
			t.Fatalf("catalog %d %s", status, body)
		}
		url += "/ses_fixture"
		status, body = adapterRequest(t, client, "GET", url, nil, nil)
		var page protocol.ConversationPage
		if status != 200 || json.Unmarshal(body, &page) != nil || len(page.Messages) != 2 || page.Messages[0].Text != "ask" || page.Messages[1].Text != "hello" || page.Access == nil {
			t.Fatalf("page %d %s", status, body)
		}
		if page.NextCursor == nil {
			t.Fatal("missing cursor")
		}
		code, data := adapterRequest(t, client, "GET", url+"?cursor="+*page.NextCursor, nil, nil)
		var older protocol.ConversationPage
		if code != 200 || json.Unmarshal(data, &older) != nil || len(older.Messages) != 1 || older.Messages[0].Text != "past" {
			t.Fatalf("old page %d %s", code, data)
		}
		status, body = adapterRequest(t, client, "POST", url+"/messages", map[string]any{"text": "blocked", "accessBinding": page.Access.Binding}, nil)
		if status != 501 {
			t.Fatalf("unsupported mutation: %d %s", status, body)
		}
	}
}
func TestLocalReaderRejectsUnsafeProfiles(t *testing.T) {
	p := newLocalReader("opencode")
	p.path = filepath.Join(t.TempDir(), "source.json")
	for _, data := range []string{`{"port":0,"profile":"test"}`, `{"port":1234,"profile":"test","cookie":"private"}`, `{"port":1234,"profile":"test","authorization":"private"}`} {
		if err := os.WriteFile(p.path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := p.request(context.Background(), "session", nil, nil); err == nil {
			t.Fatal("unsafe profile")
		}
		if _, _, err := p.endpoint(); err == nil {
			t.Fatal("unsafe endpoint")
		}
	}
}

func extendedServer(t *testing.T, ids []string, private []Adapter) (*Server, string, *http.Client) {
	t.Helper()
	return extendedServerWithStore(t, ids, private, nil)
}

func extendedServerWithStore(t *testing.T, ids []string, private []Adapter, store *uploads.Store) (*Server, string, *http.Client) {
	t.Helper()
	endpoint := newTestServer(t, ServerOptions{Identity: &ServiceIdentity{SessionMode: "standalone"}, Adapters: private})
	worker, err := NewUserWorker(endpoint.URL, StaticUserWorkerToken(testToken), nil, "", DefaultUserWorkerTimeouts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(worker.Close)
	return encryptedAdapterServer(t, gatewaySourceAdapters(ids, worker, func(string, string) {}, Adapter{}, store), nil)
}

func TestAbsentProvidersHaveNoGrants(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv("XDG_DATA_HOME", root)
	t.Setenv("XDG_STATE_HOME", root)
	ids := []string{"agora-desktop", "opencode", "deepseek-harness"}
	var adapters []Adapter
	for _, id := range ids {
		adapters = append(adapters, providerAdapter(id, root, nil))
	}
	_, base, client := extendedServer(t, ids, adapters)
	status, data := adapterRequest(t, client, "GET", base+"/v1/info?sourceCatalog=2", nil, nil)
	var info infoResponse
	if status != 200 || json.Unmarshal(data, &info) != nil || len(info.Sources) != 3 {
		t.Fatalf("discovery %d %s", status, data)
	}
	for _, d := range info.Sources {
		c := d.Capabilities
		if d.State != "unavailable" || c.Create || c.IdleSend || c.Stop || c.History || c.Live || c.Models || len(c.Settings) > 0 || c.Controls == nil || *c.Controls != (protocol.SessionControls{}) {
			t.Fatalf("offline grant: %+v", d)
		}
	}
}
