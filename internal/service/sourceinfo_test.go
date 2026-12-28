package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

func TestGatewayInfoReadsOneFreshWorkerSnapshot(t *testing.T) {
	var calls atomic.Int32
	var revision atomic.Int32
	revision.Store(1)
	ids := []string{codexCLISource, claudeCodeSource, claudeDesktopSource}
	privateAdapters := make([]Adapter, 0, len(ids))
	for _, id := range ids {
		adapter := fixtureAdapter(id, newAdapterFixture(), nil)
		adapter.Scope = func(context.Context) (string, error) {
			if revision.Load() == 1 {
				return "scope_first", nil
			}
			return "scope_second", nil
		}
		adapter.CapabilitySource = func(context.Context) (protocol.AdapterCapabilities, error) {
			caps := fixtureCaps()
			caps.History = revision.Load() == 1
			return caps, nil
		}
		privateAdapters = append(privateAdapters, adapter)
	}
	private := newTestServer(t, ServerOptions{Adapters: privateAdapters})
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/v1/info" {
			calls.Add(1)
			timer := time.NewTimer(275 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-request.Context().Done():
				return
			}
			if revision.Load() == 3 {
				http.Error(w, `{"error":"offline"}`, http.StatusServiceUnavailable)
				return
			}
		}
		private.Config.Handler.ServeHTTP(w, request)
	}))
	defer endpoint.Close()
	worker, err := NewUserWorker(endpoint.URL, StaticUserWorkerToken(testToken), nil, "", DefaultUserWorkerTimeouts)
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	adapters := gatewaySourceAdapters(ids, worker, func(string, string) {}, Adapter{}, nil)
	_, base, client := encryptedAdapterServer(t, adapters, nil)
	for iteration := int32(1); iteration <= 3; iteration++ {
		revision.Store(iteration)
		started := time.Now()
		status, body := adapterRequest(t, client, http.MethodGet, base+"/v1/info", nil, nil)
		elapsed := time.Since(started)
		var info infoResponse
		if status != http.StatusOK || json.Unmarshal(body, &info) != nil || len(info.Adapters) != len(ids) {
			t.Fatalf("invalid source discovery: status=%d", status)
		}
		if calls.Load() != iteration {
			t.Fatalf("public discovery repeated complete worker discovery: calls=%d requests=%d elapsed=%s", calls.Load(), iteration, elapsed)
		}
		if elapsed >= 2*time.Second {
			t.Fatalf("discovery exceeds installed readiness budget: %s", elapsed)
		}
		for _, descriptor := range info.Adapters {
			expectedScope := "scope_first"
			if iteration == 2 {
				expectedScope = "scope_second"
			}
			if iteration == 3 {
				if descriptor.State != "unavailable" || descriptor.Capabilities.History || descriptor.Capabilities.Stop {
					t.Fatal("failed discovery retained earlier authority")
				}
				continue
			}
			if descriptor.NativeScopeID != expectedScope || descriptor.Capabilities.History != (iteration == 1) {
				t.Fatalf("discovery reused stale evidence: source=%s scope=%s history=%v", descriptor.ID, descriptor.NativeScopeID, descriptor.Capabilities.History)
			}
		}
	}
}

func TestPrivateScopeChecksDoNotRepeatLiveDiscovery(t *testing.T) {
	var reads, status, limits atomic.Int32
	var gone atomic.Bool
	a := fixtureAdapter(codexCLISource, newAdapterFixture(), nil)
	a.Scope = func(context.Context) (string, error) {
		reads.Add(1)
		if gone.Load() {
			return "", protocol.ErrSessionGone
		}
		return "live_scope", nil
	}
	a.Status = func() AdapterStatus {
		status.Add(1)
		return AdapterStatus{State: "connected"}
	}
	a.CapabilitySource = func(context.Context) (protocol.AdapterCapabilities, error) {
		limits.Add(1)
		return fixtureCaps(), nil
	}
	private := newTestServer(t, ServerOptions{Identity: &ServiceIdentity{SessionMode: "standalone"}, Adapters: []Adapter{a}})
	worker, err := NewUserWorker(private.URL, StaticUserWorkerToken(testToken), nil, "", DefaultUserWorkerTimeouts)
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	s := newUserSource(worker, a.ID, nil)
	ctx := context.Background()
	if d, err := s.descriptor(ctx, scopeFence); err != nil || d.NativeScopeID != "live_scope" || d.Capabilities.Live || d.Capabilities.History || d.Capabilities.Stop || d.Capabilities.Create {
		t.Fatalf("identity-only answer: %+v %v", d, err)
	}
	if scope, err := s.scope(ctx); err != nil || scope != "live_scope" || reads.Load() != 2 || limits.Load() != 0 || status.Load() != 0 {
		t.Fatalf("fresh identity check ran discovery: %q %v, probes=%d/%d/%d", scope, err, reads.Load(), limits.Load(), status.Load())
	}
	view := withSourceInfoSnapshot(ctx, false)
	if _, err = s.scope(view); err != nil {
		t.Fatal(err)
	}
	if c, err := s.capabilities(view); err != nil || !c.History || reads.Load() != 3 || limits.Load() != 1 || status.Load() != 0 {
		t.Fatalf("one private view: %+v %v, probes=%d/%d/%d", c, err, reads.Load(), limits.Load(), status.Load())
	}
	if st := s.status(ctx); st.State != "connected" || status.Load() != 1 {
		t.Fatalf("full discovery omitted live status: %+v", st)
	}
	gone.Store(true)
	if _, err = s.scope(ctx); !errors.Is(err, protocol.ErrSessionGone) || reads.Load() != 5 || limits.Load() != 2 || status.Load() != 1 {
		t.Fatalf("closed terminal reused discovery: %v, probes=%d/%d/%d", err, reads.Load(), limits.Load(), status.Load())
	}
}

func TestIndividualSourceReadIsolatesOwnerChecks(t *testing.T) {
	f := &actionFixture{}
	a := providerAdapterFor("agora-desktop", f, nil)
	var reads atomic.Int32
	other := providerAdapter("deepseek-harness", "", nil)
	other.Scope = func(context.Context) (string, error) {
		reads.Add(1)
		return "other", nil
	}
	_, base, c := extendedServer(t, []string{a.ID, other.ID}, []Adapter{a, other})
	if code, body := adapterRequest(t, c, "GET", base+"/v1/adapters/agora-desktop/sessions/chat/topology", nil, nil); code != 200 || reads.Load() != 0 {
		t.Fatalf("individual read %d checked another source %d times: %s", code, reads.Load(), body)
	}
	// Private filters cannot change public discovery. Both gateway adapters
	// should share one worker call per discovery, never across calls.
	for i := int32(1); i <= 2; i++ {
		code, body := adapterRequest(t, c, "GET", base+"/v1/info?source=agora-desktop&sourceCatalog=2&projection=scope", nil, nil)
		var info infoResponse
		if code != 200 || json.Unmarshal(body, &info) != nil || len(info.Sources) != 2 || reads.Load() != i {
			t.Fatalf("discovery %d read %d times: %s", code, reads.Load(), body)
		}
	}
}
