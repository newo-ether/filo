package claude

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTerminalRegistrationOwnsBlankAndResumedSessionUntilExit(t *testing.T) {
	a, first, path := transcriptFixture(t, "terminal", 0)
	ctx := context.Background()
	check := func(want, nonce string) {
		t.Helper()
		page, err := a.List(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		page = page.VisibleCatalog()
		if want == "" {
			if len(page.Sessions) != 0 {
				t.Fatal("detached transcript became a live session")
			}
			return
		}
		if len(page.Sessions) != 1 || page.Sessions[0].ID != want || page.Sessions[0].Access == nil ||
			page.Sessions[0].Access.Binding != nonce || page.Sessions[0].Draft {
			t.Fatal("registration missing before first message", page)
		}
	}
	check(fixtureSession, first)
	status, _ := bridgeCall(t, a, "revoke", envelope{SessionID: fixtureSession, Nonce: first})
	if status != http.StatusOK {
		t.Fatal(status)
	}
	check("", "")
	resumed := filepath.Join(filepath.Dir(path), fixtureOther+".jsonl")
	if err := os.WriteFile(resumed, []byte(`{"type":"custom-title","customTitle":"Review"}`), 0600); err != nil {
		t.Fatal(err)
	}
	nonce := registerFixture(t, a, fixtureOther)
	status, _ = bridgeCall(t, a, "push", envelope{SessionID: fixtureOther, Nonce: nonce, Sequence: 1,
		Events: []modEvent{{Kind: "metadata", TranscriptPath: resumed}}})
	if status != http.StatusOK {
		t.Fatal(status)
	}
	check(fixtureOther, nonce)
	if a.ValidateAccess(ctx, fixtureSession, first) == nil {
		t.Fatal("old terminal grant survived resume")
	}
	expired := a.now().Add(DefaultTTL)
	a.now = func() time.Time { return expired }
	check("", "")
	if a.ValidateAccess(ctx, fixtureOther, nonce) == nil {
		t.Fatal("expired registration retained access")
	}
}

func terminalStampedCall(t *testing.T, a http.Handler, input registerRequest, generation uint64) (int, bridgeResponse) {
	t.Helper()
	return bridgeCall(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("X-Filo-Terminal-Generation", fmt.Sprint(generation))
		a.ServeHTTP(w, r)
	}), "register", input)
}

func TestTerminalGenerationIsPrivateToStrictRegistration(t *testing.T) {
	a := fixtureAdapter(t)
	bridge := SharedBridge(a)
	request := registerRequest{SessionID: fixtureSession, Instance: fixtureOther, Origin: "terminal"}
	for _, values := range [][]string{{""}, {"0"}, {"01"}, {"-1"}, {"+1"}, {"1.0"}, {"1,2"}, {"2", "3"}, {"9007199254740992"}} {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, v := range values {
				r.Header.Add("X-Filo-Terminal-Generation", v)
			}
			bridge.ServeHTTP(w, r)
		})
		if code, _ := bridgeCall(t, handler, "register", request); code != http.StatusBadRequest {
			t.Fatal("invalid terminal stamp", values, code)
		}
	}
	if code, _ := bridgeCall(t, bridge, "register", map[string]any{"sessionId": fixtureSession, "instance": fixtureOther, "origin": "terminal", "generation": 1}); code != http.StatusBadRequest {
		t.Fatal("accepted new JSON field")
	}
	request.Origin = "desktop"
	if code, _ := terminalStampedCall(t, bridge, request, 1); code != http.StatusBadRequest {
		t.Fatal("accepted desktop stamp")
	}
	request.Origin = "terminal"
	code, legacy := bridgeCall(t, bridge, "register", request)
	if code != http.StatusOK || legacy.Nonce == "" {
		t.Fatal("old plugin registration refused")
	}
	code, current := terminalStampedCall(t, bridge, request, 1<<53-1)
	if code != http.StatusOK || current.Nonce == legacy.Nonce {
		t.Fatal("current plugin lost its new binding")
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("X-Filo-Terminal-Generation", "2")
		bridge.ServeHTTP(w, r)
	})
	if code, _ := bridgeCall(t, handler, "revoke", envelope{SessionID: fixtureSession, Nonce: current.Nonce}); code != http.StatusBadRequest || a.ValidateAccess(t.Context(), fixtureSession, current.Nonce) != nil {
		t.Fatal("stamp used outside registration")
	}
}

func TestTerminalResumeRetiresOnlyTheSameObserverWhenRevokeIsLost(t *testing.T) {
	const left = "70000000-0000-4000-8000-000000000001"
	const right = "70000000-0000-4000-8000-000000000002"
	const third = "10000000-0000-4000-8000-000000000003"
	a := fixtureAdapter(t)
	ctx := context.Background()
	register := func(id, instance string, generation uint64, want int) string {
		t.Helper()
		code, result := terminalStampedCall(t, a, registerRequest{
			SessionID: id, Instance: instance, Origin: "terminal",
		}, generation)
		if code != want {
			t.Fatalf("register returned %d, want %d", code, want)
		}
		return result.Nonce
	}
	old := register(fixtureSession, left, 1, http.StatusOK)
	sibling := register(fixtureOther, right, 1, http.StatusOK)
	register(fixtureOther, left, 2, http.StatusConflict)
	if a.ValidateAccess(ctx, fixtureSession, old) != nil || a.ValidateAccess(ctx, fixtureOther, sibling) != nil {
		t.Fatal("conflicting registration displaced a live terminal")
	}
	next := register(third, left, 3, http.StatusOK)
	register(fixtureSession, left, 2, http.StatusConflict)
	register(third, left, 3, http.StatusConflict)
	code, _ := bridgeCall(t, a, "register", registerRequest{SessionID: fixtureSession, Instance: left, Origin: "terminal"})
	if code != http.StatusConflict {
		t.Fatal("an unversioned request displaced a newer observer")
	}
	if a.ValidateAccess(ctx, fixtureSession, old) == nil || a.ValidateAccess(ctx, third, next) != nil ||
		a.ValidateAccess(ctx, fixtureOther, sibling) != nil {
		t.Fatal("resume retained an old grant or dropped a sibling")
	}
	code, _ = bridgeCall(t, a, "pull", envelope{SessionID: fixtureSession, Nonce: old})
	if code != http.StatusConflict {
		t.Fatal("old observer renewed its lease")
	}
	back := register(fixtureSession, left, 4, http.StatusOK)
	code, _ = bridgeCall(t, a, "revoke", envelope{SessionID: fixtureSession, Nonce: old})
	if code != http.StatusConflict || old == back || a.ValidateAccess(ctx, fixtureSession, back) != nil ||
		a.ValidateAccess(ctx, third, next) == nil {
		t.Fatal("delayed revoke crossed a registration")
	}
	code, _ = bridgeCall(t, a, "revoke", envelope{SessionID: fixtureSession, Nonce: back})
	if code != http.StatusOK {
		t.Fatal(code)
	}
	register(third, left, 3, http.StatusConflict)
	register(fixtureSession, left, 5, http.StatusOK)
}

func TestTerminalGenerationHistoryIsBoundedAndExpires(t *testing.T) {
	a := fixtureAdapter(t)
	now := time.Unix(1000, 0)
	a.now = func() time.Time { return now }
	request := registerRequest{SessionID: fixtureSession, Origin: "terminal"}
	for i := 0; i < maxTerminalObservers; i++ {
		request.Instance = fmt.Sprintf("70000000-0000-4000-8000-%012d", i)
		code, registered := terminalStampedCall(t, a, request, 1)
		if code != http.StatusOK {
			t.Fatal(i, code)
		}
		code, _ = bridgeCall(t, a, "revoke", envelope{SessionID: fixtureSession, Nonce: registered.Nonce})
		if code != http.StatusOK {
			t.Fatal(code)
		}
	}
	request.Instance = "80000000-0000-4000-8000-000000000001"
	if code, _ := terminalStampedCall(t, a, request, 1); code != http.StatusConflict {
		t.Fatal("unbounded observer history")
	}
	now = now.Add(DefaultTTL)
	code, registered := terminalStampedCall(t, a, request, 1)
	if code != http.StatusOK || len(a.terminalObservers) != 1 {
		t.Fatal("retired observers were not pruned", code)
	}
	now = now.Add(DefaultTTL)
	if a.ValidateAccess(context.Background(), fixtureSession, registered.Nonce) == nil {
		t.Fatal("expired binding retained access")
	}
	if code, _ := terminalStampedCall(t, a, request, 1); code != http.StatusConflict {
		t.Fatal("late registration revived expired owner")
	}
	now = now.Add(DefaultTTL)
	a.Status()
	if len(a.terminalObservers) != 0 {
		t.Fatal("expired observer metadata retained")
	}
}

func TestTerminalResumeAtCapacityChecksGenerationBeforeReplacingTheOldOwner(t *testing.T) {
	a := fixtureAdapter(t)
	ctx := context.Background()
	active := registerRequest{Origin: "terminal", Instance: "70000000-0000-4000-8000-000000000001", SessionID: fixtureSession}
	code, original := terminalStampedCall(t, a, active, 1)
	if code != http.StatusOK {
		t.Fatal(code)
	}
	for i := 0; i < maxSessions-1; i++ {
		registerFixture(t, a, fmt.Sprintf("90000000-0000-4000-8000-%012d", i))
	}
	active.SessionID = fixtureOther
	for _, invalid := range []uint64{0, 1 << 53} {
		code, _ := terminalStampedCall(t, a, active, invalid)
		if code != http.StatusBadRequest || a.ValidateAccess(ctx, fixtureSession, original.Nonce) != nil {
			t.Fatal("invalid generation moved an active session")
		}
	}
	code, resumed := terminalStampedCall(t, a, active, 2)
	if code != http.StatusOK || len(a.registrations) != maxSessions ||
		a.ValidateAccess(ctx, fixtureOther, resumed.Nonce) != nil || a.ValidateAccess(ctx, fixtureSession, original.Nonce) == nil {
		t.Fatal("a single mounted session required two slots", code)
	}
}
