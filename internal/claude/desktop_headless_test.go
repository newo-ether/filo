package claude

import "testing"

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
	a.hostToEngine[fixtureHostSession] = fixtureSession
	a.engineToHost[fixtureSession] = fixtureHostSession
	engine, entry, err := a.resolveLocked(fixtureHostSession)
	a.mu.Unlock()
	if err != nil || engine != fixtureSession || entry != nil {
		t.Fatalf("headless host identity did not resolve to its registration: engine=%q entry=%v err=%v", engine, entry, err)
	}
}
