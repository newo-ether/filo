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

// A headless Desktop registration is accepted only against a Desktop session
// record proof, and it never carries the catalog anchor slot.
func TestHeadlessRegistrationRequiresDesktopSessionRecord(t *testing.T) {
	a := nativeOriginFixture(t, "desktop")
	desktopIdentityFixture(t)
	status, response := bridgeCall(t, a, "register", registerRequest{
		SessionID: fixtureOther, Instance: "headless-fixture", Origin: "desktop", Headless: true})
	if status != 403 || response.Error == "" {
		t.Fatalf("unverified headless registration accepted: %d %+v", status, response)
	}
	status, response = bridgeCall(t, a, "register", registerRequest{
		SessionID: fixtureSession, Instance: "headless-fixture", Origin: "desktop", Headless: true})
	if status != 200 || response.Nonce == "" {
		t.Fatalf("record-proven headless registration refused: %d %+v", status, response)
	}
	a.mu.Lock()
	r := a.registrations[fixtureSession]
	headless := r != nil && r.headless
	a.mu.Unlock()
	if !headless {
		t.Fatal("verified headless registration lost its flag")
	}
}

func TestHeadlessRegistrationNeverCarriesCatalogAnchor(t *testing.T) {
	a := nativeOriginFixture(t, "desktop")
	desktopIdentityFixture(t)
	writeCatalogRecord(t, catalogTestHost, catalogTestEngine)
	status, _ := bridgeCall(t, a, "register", registerRequest{
		SessionID: catalogTestEngine, Instance: "headless-only", Origin: "desktop", Headless: true})
	if status != 200 {
		t.Fatalf("headless registration refused: %d", status)
	}
	a.mu.Lock()
	anchor := a.desktopAnchorLocked()
	a.mu.Unlock()
	if anchor != nil {
		t.Fatal("headless registration carried the catalog anchor")
	}
	bridgeCall(t, a, "register", registerRequest{
		SessionID: fixtureSession, Instance: "mounted-anchor", Origin: "desktop"})
	a.mu.Lock()
	anchor = a.desktopAnchorLocked()
	mounted := anchor != nil && anchor.nativeID == fixtureSession && !anchor.headless
	a.mu.Unlock()
	if !mounted {
		t.Fatal("mounted registration did not take the catalog anchor")
	}
}

// A headless registration resolves its catalog host identity exactly like a
// mounted one, so phone sends route to the native user prompt path.
func TestHeadlessRegistrationResolvesHostIdentity(t *testing.T) {
	a := nativeOriginFixture(t, "desktop")
	desktopIdentityFixture(t)
	status, _ := bridgeCall(t, a, "register", registerRequest{
		SessionID: fixtureSession, Instance: "headless-route", Origin: "desktop", Headless: true})
	if status != 200 {
		t.Fatalf("headless registration refused: %d", status)
	}
	a.mu.Lock()
	engine, entry, err := a.resolveLocked(fixtureHostSession)
	a.mu.Unlock()
	if err != nil || engine != fixtureSession || entry != nil {
		t.Fatalf("headless host identity did not resolve to its registration: engine=%q entry=%v err=%v", engine, entry, err)
	}
}

// A reconnect may return straight to a bookmarked host while the Mod's
// list_sessions call is still pending. The host must resolve before the first list request.
func TestDesktopHostReadableBeforeFirstCatalogRequest(t *testing.T) {
	a := nativeOriginFixture(t, "desktop")
	desktopIdentityFixture(t)
	writeCatalogRecord(t, catalogTestHost, catalogTestEngine)
	var changed string
	a.onChange = func(id string) { changed = id }
	nonce := registerOriginFixture(t, a, "desktop", fixtureSession)
	ctx := context.Background()
	page, err := a.Read(ctx, fixtureHostSession, "", true, nil)
	if err != nil || page.Access == nil || page.Access.Binding != nonce || changed != fixtureHostSession {
		t.Fatalf("cold host read or change notification lost the registration: %v, %q", err, changed)
	}
	if _, err := a.Access(ctx, catalogTestHost); err == nil {
		t.Fatal("registration alone exposed a different historical row")
	}
	if len(a.catalog) != 0 || a.registrations[fixtureSession].catalog != nil {
		t.Fatal("read initiated or published a catalog")
	}
	next := registerOriginFixture(t, a, "desktop", fixtureSession)
	if nonce == next || a.ValidateAccess(ctx, fixtureHostSession, nonce) == nil || a.ValidateAccess(ctx, fixtureHostSession, next) != nil {
		t.Fatal("a reconnected host must rotate its binding")
	}
}

func TestDesktopHostDoesNotGuessAcrossRegistrations(t *testing.T) {
	a := nativeOriginFixture(t, "desktop")
	record := desktopIdentityFixture(t)
	nonce := registerOriginFixture(t, a, "desktop", fixtureSession)
	seedCatalog(t, a, fixtureSession, nonce, catalogTestListing)
	ctx := context.Background()
	if err := a.ValidateAccess(ctx, fixtureHostSession, nonce); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(record.path); err != nil {
		t.Fatal(err)
	}
	writeCatalogRecord(t, catalogTestHost, fixtureSession)
	next := registerOriginFixture(t, a, "desktop", fixtureSession)
	if err := a.ValidateAccess(ctx, catalogTestHost, next); err != nil {
		t.Fatal(err)
	}
	if err := a.ValidateAccess(ctx, fixtureHostSession, next); err == nil {
		t.Fatal("the previous host still resolves to the new registration")
	}
}

func TestDesktopReconnectRequiresUniqueNativeFiles(t *testing.T) {
	for _, testcase := range []struct {
		name, host, engine string
	}{
		{"duplicate host", fixtureHostSession, catalogTestEngine},
		{"duplicate record", fixtureHostSession, fixtureSession},
		{"duplicate engine", catalogTestHost, fixtureSession},
	} {
		t.Run(testcase.name, func(t *testing.T) {
			ctx := context.Background()
			identity := desktopIdentityFixture(t)
			second := filepath.Join(filepath.Dir(filepath.Dir(identity.path)), "second-account", testcase.host+".json")
			writeDesktopIdentityFixture(t, second, testcase.host, testcase.engine)
			writeCatalogRecord(t, catalogInboxHost, fixtureOther)
			a := nativeOriginFixture(t, "desktop")
			status, _ := bridgeCall(t, a, "register", registerRequest{SessionID: fixtureSession, Instance: "headless-route", Origin: "desktop", Headless: true})
			if status != http.StatusForbidden {
				t.Fatal("ambiguous record qualified a headless registration")
			}
			nonce := registerOriginFixture(t, a, "desktop", fixtureSession)
			if err := a.ValidateAccess(ctx, fixtureHostSession, nonce); err == nil {
				t.Fatal("ambiguous host got a live binding")
			}
			if err := a.ValidateAccess(ctx, fixtureSession, nonce); err != nil {
				t.Fatal("mounted engine ID unavailable")
			}
			page := seedCatalog(t, a, fixtureSession, nonce, catalogTestListing)
			if row, ok := rowByID(page, fixtureHostSession); !ok || row.Access != nil {
				t.Fatal("listing coupled an ambiguous host to the mounted engine")
			}
			other := registerOriginFixture(t, a, "desktop", fixtureOther)
			if err := a.ValidateAccess(ctx, catalogInboxHost, other); err != nil {
				t.Fatal("unrelated unique native mapping lost")
			}
		})
	}
}

func TestDesktopReconnectDropsAliasOnIncompleteScan(t *testing.T) {
	desktopIdentityFixture(t)
	a := nativeOriginFixture(t, "desktop")
	ctx := context.Background()
	before := registerOriginFixture(t, a, "desktop", fixtureSession)
	if err := a.ValidateAccess(ctx, fixtureHostSession, before); err != nil {
		t.Fatal(err)
	}
	setDesktopDataDir(t, t.TempDir())
	after := registerOriginFixture(t, a, "desktop", fixtureSession)
	if err := a.ValidateAccess(ctx, fixtureHostSession, after); err == nil {
		t.Fatal("reused mapping without native proof")
	}
	if err := a.ValidateAccess(ctx, fixtureSession, after); err != nil {
		t.Fatal("missing metadata revoked the live engine")
	}
}

func TestDesktopHostBeyondCatalogRowLimit(t *testing.T) {
	desktopIdentityFixture(t)
	for i := range maxCatalogRows {
		engine := fmt.Sprintf("00000000-0000-4000-8000-%012x", i+1)
		writeCatalogRecord(t, "local_"+engine, engine)
	}
	a := nativeOriginFixture(t, "desktop")
	nonce := registerOriginFixture(t, a, "desktop", fixtureSession)
	ctx := context.Background()
	if err := a.ValidateAccess(ctx, fixtureHostSession, nonce); err != nil {
		t.Fatal("a large native history broke direct host access", err)
	}
	page := seedCatalog(t, a, fixtureSession, nonce, catalogTestListing)
	if len(page.Sessions) != maxCatalogRows || len(a.catalog) != maxCatalogRows {
		t.Fatalf("catalog exceeded its bound or lost rows: %d, %d", len(page.Sessions), len(a.catalog))
	}
	if row, ok := rowByID(page, fixtureHostSession); !ok || row.Access == nil || row.Access.Binding != nonce {
		t.Fatal("listing lost the open host or duplicated it as an engine")
	}
	// A conflict beyond the display limit is still a conflict.
	writeCatalogRecord(t, catalogInboxHost, fixtureSession)
	status, _ := bridgeCall(t, a, "register", registerRequest{
		SessionID: fixtureSession, Instance: "headless-route", Origin: "desktop", Headless: true})
	if status != http.StatusForbidden {
		t.Fatal("a conflict beyond the listing cap qualified a background registration")
	}
}

func TestDesktopDelayedListCannotAuthorizeAnotherMount(t *testing.T) {
	a, first := catalogFixture(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.refreshCatalog(context.Background())
	}()
	waitModPending(t, a, fixtureSession)
	command := pullCatalogCommand(t, a, fixtureSession, first, "list_sessions")
	id, _ := command["id"].(string)
	second := registerOriginFixture(t, a, "desktop", fixtureOther)
	a.mu.Lock()
	a.registrations[fixtureOther].updated = a.now().Add(time.Second)
	a.mu.Unlock()
	if code, _ := bridgeCall(t, a, "result", envelope{SessionID: fixtureSession, Nonce: first,
		Result: &modCommandResult{ID: id, OK: true, Tool: &desktopToolResult{Status: "matched", Text: catalogTestListing}}}); code != http.StatusOK {
		t.Fatal("old mount could not report its result")
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("refresh did not finish")
	}
	ctx := context.Background()
	if a.ValidateAccess(ctx, catalogTestHost, second) == nil || len(a.catalog) != 0 {
		t.Fatal("an old list was used as proof for another mount")
	}
	seedCatalog(t, a, fixtureOther, second, catalogTestListing)
	if err := a.ValidateAccess(ctx, catalogTestHost, second); err != nil {
		t.Fatal("the new mount did not get its own catalog", err)
	}
}
