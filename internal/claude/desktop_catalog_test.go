package claude

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

// The catalog fixture keeps three distinct native identities: the anchor
// registration (engine fixtureSession / host fixtureHostSession), one paused
// listing-only session and two more rows the native listing reports.
const (
	catalogTestHost     = "local_40000000-0000-4000-8000-000000000004"
	catalogTestEngine   = "50000000-0000-4000-8000-000000000005"
	catalogArchivedHost = "local_60000000-0000-4000-8000-000000000006"
	catalogInboxHost    = "local_70000000-0000-4000-8000-000000000007"
)

const catalogTestListing = "[" +
	`{"sessionId":"` + fixtureHostSession + `","title":"Greeting","cwd":"F:\\workspace","isArchived":false,"isRunning":false,"state":"idle","lastActivityAt":"2026-12-11T09:00:00.000Z"},` +
	`{"sessionId":"` + catalogTestHost + `","title":"Test","cwd":"F:\\workspace\\filo-claude-test","isArchived":false,"isRunning":false,"state":"idle","lastActivityAt":"2026-12-11T10:00:00.000Z"},` +
	`{"sessionId":"` + catalogArchivedHost + `","title":"Old","cwd":"F:\\workspace\\old","isArchived":true,"isRunning":false,"state":"idle","lastActivityAt":"2026-12-01T08:00:00.000Z"},` +
	`{"sessionId":"` + catalogInboxHost + `","title":"Inbox","cwd":"F:\\workspace\\inbox","isArchived":false,"isRunning":false,"state":"unread","lastActivityAt":"2026-12-11T10:30:00.000Z"}` +
	"]"

const catalogTranscript = `{"type":"user","uuid":"20000000-0000-4000-8000-000000000009","sessionId":"` + catalogTestEngine + `","entrypoint":"claude-desktop-3p","timestamp":"2026-12-10T10:00:00Z","message":{"role":"user","content":"hello from native"}}` + "\n"

func catalogFixture(t *testing.T) (*Adapter, string) {
	t.Helper()
	a := nativeOriginFixture(t, "desktop")
	nonce := registerOriginFixture(t, a, "desktop", fixtureSession)
	desktopIdentityFixture(t)
	return a, nonce
}

func writeCatalogRecord(t *testing.T, hostID, engineID string) {
	t.Helper()
	writeDesktopIdentityFixture(t, filepath.Join(os.Getenv("LOCALAPPDATA"),
		"Claude-3p", "claude-code-sessions", "profile", "account", hostID+".json"), hostID, engineID)
}

func writeCatalogRecordWithSelection(t *testing.T, hostID, engineID, model, effort string) {
	t.Helper()
	path := filepath.Join(os.Getenv("LOCALAPPDATA"),
		"Claude-3p", "claude-code-sessions", "profile", "account", hostID+".json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]any{"sessionId": hostID, "cliSessionId": engineID,
		"model": model, "effort": effort})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestDesktopCatalogRowRuntimeReportsPersistedSelection(t *testing.T) {
	a, nonce := catalogFixture(t)
	writeCatalogRecordWithSelection(t, catalogTestHost, catalogTestEngine, "claude-sonnet-5", "max")
	writeCatalogRecordWithSelection(t, catalogInboxHost, "50000000-0000-4000-8000-00000000000a",
		"bad\tmodel", "weird")
	seedCatalog(t, a, fixtureSession, nonce, catalogTestListing)
	ctx := context.Background()
	page, err := a.Read(ctx, catalogTestHost, "", false, nil)
	if err != nil || page.Runtime == nil || page.Runtime.Model == nil || *page.Runtime.Model != "claude-sonnet-5" ||
		!page.Runtime.Effort.Known || page.Runtime.Effort.Value == nil || *page.Runtime.Effort.Value != "max" {
		t.Fatalf("catalog row lost its persisted selection: %+v %v", page.Runtime, err)
	}
	// A row without a record file reports neither value.
	empty, err := a.Read(ctx, catalogArchivedHost, "", false, nil)
	if err != nil || empty.Runtime == nil || empty.Runtime.Model != nil || empty.Runtime.Effort.Known {
		t.Fatalf("selection-less row invented a runtime selection: %+v %v", empty.Runtime, err)
	}
	// Malformed native values are dropped instead of displayed.
	foreign, err := a.Read(ctx, catalogInboxHost, "", false, nil)
	if err != nil || foreign.Runtime == nil || foreign.Runtime.Model != nil || foreign.Runtime.Effort.Known {
		t.Fatalf("malformed selection leaked into the runtime: %+v %v", foreign.Runtime, err)
	}
}

func waitModPending(t *testing.T, a *Adapter, session string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		a.mu.Lock()
		r := a.registrations[session]
		queued := r != nil && (r.pending != nil || r.catalog != nil)
		a.mu.Unlock()
		if queued {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("native command was never queued")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// pullCatalogCommand delivers exactly one pending catalog tool command the
// way the native Mod does, then refuses a second delivery.
func pullCatalogCommand(t *testing.T, a *Adapter, session, nonce, tool string) map[string]any {
	t.Helper()
	status, response := bridgeCall(t, a, "pull", envelope{SessionID: session, Nonce: nonce})
	if status != http.StatusOK || len(response.Commands) != 1 {
		t.Fatalf("catalog command not delivered: %d %+v", status, response)
	}
	command, ok := response.Commands[0].(map[string]any)
	if !ok || command["operation"] != "desktop-tool" || command["tool"] != desktopToolPrefix+tool {
		t.Fatalf("catalog pulled a foreign command: %+v", response.Commands[0])
	}
	if id, _ := command["id"].(string); !opaque.MatchString(id) {
		t.Fatalf("catalog command identity malformed: %+v", command)
	}
	if _, again := bridgeCall(t, a, "pull", envelope{SessionID: session, Nonce: nonce}); len(again.Commands) != 0 {
		t.Fatal("catalog command delivered twice")
	}
	return command
}

// runCatalogOp drives one blocking catalog operation: fn runs in a goroutine,
// the pending command is pulled and the given outcome published. It returns
// the pulled command and the wire status of the published result.
func runCatalogOp(t *testing.T, a *Adapter, session, nonce string, fn func(), tool string, result *modCommandResult) (map[string]any, int) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	waitModPending(t, a, session)
	command := pullCatalogCommand(t, a, session, nonce, tool)
	id, _ := command["id"].(string)
	result.ID = id
	code, _ := bridgeCall(t, a, "result", envelope{SessionID: session, Nonce: nonce, Result: result})
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("catalog operation did not finish")
	}
	return command, code
}

func seedCatalog(t *testing.T, a *Adapter, session, nonce, listing string) protocol.SessionPage {
	t.Helper()
	var (
		page protocol.SessionPage
		err  error
	)
	done := make(chan struct{})
	go func() {
		defer close(done)
		page, err = a.List(context.Background(), "")
	}()
	waitModPending(t, a, session)
	command := pullCatalogCommand(t, a, session, nonce, "list_sessions")
	id, _ := command["id"].(string)
	code, _ := bridgeCall(t, a, "result", envelope{SessionID: session, Nonce: nonce,
		Result: &modCommandResult{ID: id, OK: true, Tool: &desktopToolResult{Status: "matched", Text: listing}}})
	if code != http.StatusOK {
		t.Fatalf("listing result rejected: %d", code)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("catalog listing did not finish")
	}
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func rowByID(page protocol.SessionPage, id string) (protocol.Session, bool) {
	for _, row := range page.Sessions {
		if row.ID == id {
			return row, true
		}
	}
	return protocol.Session{}, false
}

func TestDesktopCatalogListMergesNativeRowsWithHostIdentity(t *testing.T) {
	a, nonce := catalogFixture(t)
	writeCatalogRecord(t, catalogTestHost, catalogTestEngine)
	page := seedCatalog(t, a, fixtureSession, nonce, catalogTestListing)
	if len(page.Sessions) != 4 {
		t.Fatalf("merged row count = %d", len(page.Sessions))
	}
	seen := map[string]bool{}
	for _, row := range page.Sessions {
		if seen[row.ID] {
			t.Fatal("a session identity was listed twice")
		}
		seen[row.ID] = true
	}
	// The registered anchor row routes through its proven host identity.
	anchor, ok := rowByID(page, fixtureHostSession)
	if !ok || anchor.Access == nil || anchor.Status.IsZero() || *anchor.Status.Value != "unknown" {
		t.Fatalf("registered row lost its host identity or access: %+v", anchor)
	}
	if _, leaked := rowByID(page, fixtureSession); leaked {
		t.Fatal("engine UUID leaked as a display row identity")
	}
	// A listing-only row carries observation data and no execution access.
	test, ok := rowByID(page, catalogTestHost)
	if !ok || test.Access != nil || test.Title != "Test" ||
		test.Cwd != `F:\workspace\filo-claude-test` || test.Status.IsZero() || *test.Status.Value != "idle" {
		t.Fatalf("catalog row projection incorrect: %+v", test)
	}
	if archived, ok := rowByID(page, catalogArchivedHost); !ok || archived.Status.IsZero() || *archived.Status.Value != "archived" {
		t.Fatal("archived row lost its native state")
	}
	for i := 1; i < len(page.Sessions); i++ {
		if page.Sessions[i-1].ID > page.Sessions[i].ID {
			t.Fatal("merged list is unsorted")
		}
	}
	// The cached roster answers again without any native round trip.
	cached, err := a.List(context.Background(), "")
	if err != nil || len(cached.Sessions) != len(page.Sessions) {
		t.Fatalf("cached roster changed without native evidence: %d %v", len(cached.Sessions), err)
	}
	// Statuses serve both identity domains from one listing.
	statuses, err := a.Statuses(context.Background(), []string{catalogInboxHost, fixtureSession})
	if err != nil || len(statuses) != 2 {
		t.Fatalf("statuses failed: %v", err)
	}
	for _, status := range statuses {
		if status.ID == catalogInboxHost {
			if status.Status == nil || *status.Status != "idle" || !status.HasUnreadTurn {
				t.Fatal("unread listing row lost its unread evidence")
			}
		} else if status.Status == nil || *status.Status != "unknown" || status.ActiveTurnID != nil {
			t.Fatal("registered status projection changed")
		}
	}
}

func TestDesktopCatalogRoutesNonAnchorControlThroughAnchor(t *testing.T) {
	a, nonce := catalogFixture(t)
	writeCatalogRecord(t, catalogTestHost, catalogTestEngine)
	seedCatalog(t, a, fixtureSession, nonce, catalogTestListing)
	ctx := context.Background()

	// A catalog-only row has no user-message path; Send refuses it outright.
	if _, sendErr := a.Send(ctx, catalogTestHost, "OK", fixtureRow); sendErr == nil {
		t.Fatal("dormant catalog row accepted a send")
	}

	var stopErr error
	command, code := runCatalogOp(t, a, fixtureSession, nonce, func() {
		stopErr = a.Stop(ctx, catalogTestHost, "native-turn")
	}, "stop_session", &modCommandResult{OK: true, Tool: &desktopToolResult{Status: "matched"}})
	if code != http.StatusOK || stopErr != nil || command["hostSessionId"] != catalogTestHost {
		t.Fatalf("catalog stop failed: %v %+v %d", stopErr, command, code)
	}

	var renamed protocol.Session
	var renameErr error
	command, code = runCatalogOp(t, a, fixtureSession, nonce, func() {
		renamed, renameErr = a.Rename(ctx, catalogTestHost, "renamed")
	}, "set_session_title", &modCommandResult{OK: true,
		Tool: &desktopToolResult{Status: "applied", Title: stringPointer("renamed")}})
	if code != http.StatusOK || renameErr != nil || renamed.ID != catalogTestHost || renamed.Title != "renamed" ||
		renamed.Access == nil || command["title"] != "renamed" || command["hostSessionId"] != catalogTestHost {
		t.Fatalf("catalog rename result incorrect: %+v %v %+v %d", renamed, renameErr, command, code)
	}
	a.mu.Lock()
	entry, found := a.catalogLocked(catalogTestHost)
	a.mu.Unlock()
	if !found || entry.Title != "renamed" {
		t.Fatal("roster did not adopt the applied native title")
	}

	// A readback that disagrees with the requested title is refused, and the
	// cancelled dispatch stays unconfirmed instead of replaying.
	renameCtx, renameCancel := context.WithCancel(context.Background())
	renameDone := make(chan struct{})
	var mismatchErr error
	go func() {
		defer close(renameDone)
		_, mismatchErr = a.Rename(renameCtx, catalogTestHost, "other")
	}()
	waitModPending(t, a, fixtureSession)
	status, response := bridgeCall(t, a, "pull", envelope{SessionID: fixtureSession, Nonce: nonce})
	if status != http.StatusOK || len(response.Commands) != 1 {
		t.Fatalf("rename command not delivered: %d %+v", status, response)
	}
	command, _ = response.Commands[0].(map[string]any)
	id, _ := command["id"].(string)
	code, _ = bridgeCall(t, a, "result", envelope{SessionID: fixtureSession, Nonce: nonce,
		Result: &modCommandResult{ID: id, OK: true,
			Tool: &desktopToolResult{Status: "applied", Title: stringPointer("different")}}})
	if code != http.StatusConflict {
		t.Fatal("mismatched native readback accepted")
	}
	renameCancel()
	<-renameDone
	if mismatchErr == nil {
		t.Fatal("cancelled catalog rename published success")
	}

	// Archive and unarchive are the same native grant in opposite directions.
	if _, err := a.Unarchive(ctx, catalogTestHost); err == nil {
		t.Fatal("live session accepted an unarchive")
	}
	var cwd string
	var archiveErr error
	_, code = runCatalogOp(t, a, fixtureSession, nonce, func() {
		cwd, archiveErr = a.Archive(ctx, catalogTestHost)
	}, "archive_session", &modCommandResult{OK: true, Tool: &desktopToolResult{Status: "applied"}})
	if code != http.StatusOK || archiveErr != nil || cwd != `F:\workspace\filo-claude-test` {
		t.Fatalf("catalog archive failed: %q %v %d", cwd, archiveErr, code)
	}
	if _, err := a.Archive(ctx, catalogTestHost); err == nil {
		t.Fatal("archived session accepted a second archive")
	}
	access, err := a.CatalogAccess(ctx, catalogTestHost)
	if err != nil || !access.Capabilities.Archive || access.Capabilities.IdleSend ||
		access.Capabilities.Stop || access.Capabilities.Rename {
		t.Fatalf("archived row capabilities incorrect: %+v %v", access.Capabilities, err)
	}
	var unarchiveErr error
	_, code = runCatalogOp(t, a, fixtureSession, nonce, func() {
		_, unarchiveErr = a.Unarchive(ctx, catalogTestHost)
	}, "unarchive_session", &modCommandResult{OK: true, Tool: &desktopToolResult{Status: "applied"}})
	if code != http.StatusOK || unarchiveErr != nil {
		t.Fatalf("catalog unarchive failed: %v %d", unarchiveErr, code)
	}
	// The registered anchor itself stays outside the catalog grant.
	if _, err := a.Archive(ctx, fixtureSession); err == nil {
		t.Fatal("registered session gained catalog archive")
	}
}

func TestDesktopCatalogResolvesRegisteredHostIdentityToItsRegistration(t *testing.T) {
	a, nonce := catalogFixture(t)
	writeCatalogRecord(t, catalogTestHost, catalogTestEngine)
	seedCatalog(t, a, fixtureSession, nonce, catalogTestListing)
	yes := true
	if status, _ := bridgeCall(t, a, "push", envelope{SessionID: fixtureSession, Nonce: nonce, Sequence: 1,
		Events: []modEvent{{Kind: "snapshot", CanInput: &yes}}}); status != http.StatusOK {
		t.Fatal(status)
	}
	var receipt protocol.SendReceipt
	var sendErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		receipt, sendErr = a.Send(protocol.WithAccessBinding(context.Background(), nonce), fixtureHostSession, "hi", fixtureOther)
	}()
	waitModPending(t, a, fixtureSession)
	// The registered identity routes through its own command slot, not the
	// catalog: the command is a native send, not a catalog tool call.
	status, response := bridgeCall(t, a, "pull", envelope{SessionID: fixtureSession, Nonce: nonce})
	if status != http.StatusOK || len(response.Commands) != 1 {
		t.Fatalf("registered send not delivered: %d %+v", status, response)
	}
	command, _ := response.Commands[0].(map[string]any)
	if command["operation"] != "send" || command["text"] != "hi" || command["hostSessionId"] != nil {
		t.Fatalf("registered host identity leaked into a catalog command: %+v", command)
	}
	id, _ := command["id"].(string)
	if code, _ := bridgeCall(t, a, "result", envelope{SessionID: fixtureSession, Nonce: nonce,
		Result: &modCommandResult{ID: id, OK: true}}); code != http.StatusOK {
		t.Fatalf("registered send result rejected: %d", code)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("registered send did not finish")
	}
	if sendErr != nil || receipt.State != "submitted" || receipt.ClientID != fixtureOther {
		t.Fatalf("registered send receipt incorrect: %+v %v", receipt, sendErr)
	}
}

func TestDesktopCatalogEffortUsesTheRegisteredEngine(t *testing.T) {
	a, nonce := catalogFixture(t)
	writeCatalogRecord(t, catalogTestHost, catalogTestEngine)
	yes := true
	if code, _ := bridgeCall(t, a, "push", envelope{SessionID: fixtureSession, Nonce: nonce, Sequence: 1,
		Events: []modEvent{{Kind: "snapshot", CanSettings: &yes}}}); code != http.StatusOK {
		t.Fatal(code)
	}
	page := seedCatalog(t, a, fixtureSession, nonce, catalogTestListing)
	row, ok := rowByID(page, fixtureHostSession)
	if !ok || row.Access == nil || len(row.Access.Capabilities.Settings) != 1 || row.Access.Capabilities.Settings[0] != "effort" {
		t.Fatal("expected effort on the visible Desktop row")
	}
	ctx := protocol.WithAccessBinding(context.Background(), row.Access.Binding)
	settings := protocol.SessionSettings{Effort: protocol.Known("high")}
	// A dormant row can share the anchor's nonce. It never owns its settings.
	if err := a.UpdateSettings(ctx, catalogTestHost, settings); err == nil {
		t.Fatal("catalog-only row changed the anchor's effort")
	}
	if err := a.UpdateSettings(protocol.WithAccessBinding(ctx, "stale"), row.ID, settings); err == nil {
		t.Fatal("stale Desktop binding changed settings")
	}
	if a.registrations[fixtureSession].settingsChange != nil {
		t.Fatal("rejected requests left a pending setting")
	}
	done := make(chan error, 1)
	go func() { done <- a.UpdateSettings(ctx, row.ID, settings) }()
	command := mutationCommand(t, a, nonce)
	if command.Operation != "settings" || command.Settings == nil || command.Settings.Effort != settings.Effort {
		t.Fatal("Desktop effort did not reach the native Mod")
	}
	mutationResult(t, a, nonce, command)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	model, effort := "native-model", "high"
	if code, _ := bridgeCall(t, a, "push", envelope{SessionID: fixtureSession, Nonce: nonce, Sequence: 2,
		Events: []modEvent{{Kind: "start", TurnID: "next-turn"}, {Kind: "request", TurnID: "next-turn",
			Model: &model, Effort: &effort, ObservedCommand: command.ID}}}); code != http.StatusOK {
		t.Fatal(code)
	}
	read, err := a.Read(ctx, row.ID, "", false, nil)
	if err != nil || read.Runtime == nil || read.Runtime.SettingsChange == nil ||
		read.Runtime.SettingsChange.State != "confirmed" || read.Runtime.SettingsChange.ActualEffort != effort {
		t.Fatalf("missing matching request on the same Desktop row: %+v %v", read.Runtime, err)
	}
}

func TestDesktopCatalogRejectsForeignToolsAndMalformedResults(t *testing.T) {
	a, nonce := catalogFixture(t)
	writeCatalogRecord(t, catalogTestHost, catalogTestEngine)
	seedCatalog(t, a, fixtureSession, nonce, catalogTestListing)
	ctx := context.Background()
	for _, tool := range []string{"", "delete_session", "send_message", desktopToolPrefix + "list_sessions", "list_sessions_extra"} {
		if _, err := a.dispatchDesktopTool(ctx, catalogTestHost, tool, "", ""); err == nil {
			t.Fatalf("foreign catalog tool %q was admitted", tool)
		}
	}
	if _, err := a.dispatchDesktopTool(ctx, "not-a-host", "get_session", "", ""); err == nil {
		t.Fatal("catalog tool accepted a foreign session identity")
	}
	if _, err := a.dispatchDesktopTool(ctx, catalogTestHost, "get_session", "text", ""); err == nil {
		t.Fatal("read tool accepted a message payload")
	}
	var stopErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		stopErr = a.Stop(ctx, catalogTestHost, "native-turn")
	}()
	waitModPending(t, a, fixtureSession)
	command := pullCatalogCommand(t, a, fixtureSession, nonce, "stop_session")
	id, _ := command["id"].(string)
	for name, value := range map[string]*modCommandResult{
		"matched-without-ok":  {ID: id, OK: false, Tool: &desktopToolResult{Status: "matched"}},
		"matched-with-reason": {ID: id, OK: true, Tool: &desktopToolResult{Status: "matched", Reason: "host-mismatch"}},
		"matched-with-rename": {ID: id, OK: true, Rename: &desktopMetadata{Status: "applied"}, Tool: &desktopToolResult{Status: "matched"}},
		"unknown-status":      {ID: id, OK: false, Tool: &desktopToolResult{Status: "maybe"}},
		"foreign-command":     {ID: strings.Repeat("z", 43), OK: true, Tool: &desktopToolResult{Status: "matched"}},
	} {
		code, _ := bridgeCall(t, a, "result", envelope{SessionID: fixtureSession, Nonce: nonce, Result: value})
		if code != http.StatusConflict {
			t.Fatalf("%s result was accepted", name)
		}
	}
	// The dispatcher is still waiting; the confirmed outcome still finishes it.
	if code, _ := bridgeCall(t, a, "result", envelope{SessionID: fixtureSession, Nonce: nonce,
		Result: &modCommandResult{ID: id, OK: true, Tool: &desktopToolResult{Status: "matched"}}}); code != http.StatusOK {
		t.Fatalf("confirmed catalog result rejected: %d", code)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("catalog stop did not finish")
	}
	if stopErr != nil {
		t.Fatal(stopErr)
	}
}

func TestDesktopCatalogDeclaresOnlyProvenRowCapabilities(t *testing.T) {
	a, nonce := catalogFixture(t)
	writeCatalogRecord(t, catalogTestHost, catalogTestEngine)
	seedCatalog(t, a, fixtureSession, nonce, catalogTestListing)
	ctx := context.Background()
	if caps := a.Descriptor().Capabilities; !caps.Archive || !caps.Rename {
		t.Fatal("Desktop source ceiling lost its native catalog grants")
	}
	access, err := a.CatalogAccess(ctx, catalogTestHost)
	caps := access.Capabilities
	if err != nil || !caps.History || !caps.LazyMessages || caps.HistoryMode != "bounded" ||
		caps.IdleSend || !caps.Stop || !caps.Rename || !caps.Archive || caps.Create ||
		caps.ActiveSend != "unsupported" || len(caps.Settings) != 0 {
		t.Fatalf("live catalog row capabilities incorrect: %+v %v", caps, err)
	}
	if access.Binding != nonce || access.NativeScopeID != a.scope {
		t.Fatal("catalog row borrowed a foreign scope or binding")
	}
	a.mu.Lock()
	registeredCanonical := a.registrations[fixtureSession].canonical
	a.mu.Unlock()
	if access.CanonicalSessionRef == registeredCanonical {
		t.Fatal("catalog row borrowed the registration canonical identity")
	}
	// A registered row keeps the registration's own ceiling: no catalog
	// archive grant leaks onto the live session.
	registeredAccess, err := a.Access(ctx, fixtureHostSession)
	if err != nil || registeredAccess.Binding != nonce || registeredAccess.Capabilities.Archive ||
		!registeredAccess.Capabilities.Rename {
		t.Fatalf("registered row capability projection incorrect: %+v %v", registeredAccess, err)
	}
	if _, err := a.CatalogAccess(ctx, "local_90000000-0000-4000-8000-000000000009"); err == nil {
		t.Fatal("unknown identity gained catalog access")
	}
}

func TestDesktopCatalogStopCapabilityFollowsNativeEvidence(t *testing.T) {
	desktop := nativeOriginFixture(t, "desktop")
	dnonce := registerOriginFixture(t, desktop, "desktop", fixtureSession)
	yes := true
	status, _ := bridgeCall(t, desktop, "push", envelope{SessionID: fixtureSession, Nonce: dnonce, Sequence: 1,
		Events: []modEvent{{Kind: "snapshot", CanStop: &yes}}})
	if status != http.StatusOK {
		t.Fatal(status)
	}
	access, err := desktop.Access(context.Background(), fixtureSession)
	if err != nil || !access.Capabilities.Stop {
		t.Fatalf("Desktop stop capability ignored native evidence: %+v %v", access.Capabilities, err)
	}
	terminal := fixtureAdapter(t)
	tnonce := registerFixture(t, terminal, fixtureSession)
	if code, _ := bridgeCall(t, terminal, "push", envelope{SessionID: fixtureSession, Nonce: tnonce, Sequence: 1,
		Events: []modEvent{{Kind: "snapshot", CanStop: &yes}}}); code != http.StatusOK {
		t.Fatal(code)
	}
	terminalAccess, err := terminal.Access(context.Background(), fixtureSession)
	if err != nil || terminalAccess.Capabilities.Stop {
		t.Fatal("terminal stop capability was promoted without an exact active turn")
	}
}

func TestDesktopCatalogRowHistoryReadsBoundedNativeTranscript(t *testing.T) {
	a, nonce := catalogFixture(t)
	writeCatalogRecord(t, catalogTestHost, catalogTestEngine)
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", home)
	directory := filepath.Join(home, "projects", "fixture")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, catalogTestEngine+".jsonl"), []byte(catalogTranscript), 0600); err != nil {
		t.Fatal(err)
	}
	seedCatalog(t, a, fixtureSession, nonce, catalogTestListing)
	ctx := context.Background()
	page, err := a.Read(ctx, catalogTestHost, "", false, nil)
	if err != nil || len(page.Messages) != 1 || page.Messages[0].Text != "hello from native" ||
		page.Access == nil || !page.Access.Capabilities.History || page.Runtime == nil || page.Runtime.Status != "idle" {
		t.Fatalf("catalog history read failed: %+v %v", page.Messages, err)
	}
	// A row without a proven engine identity has no history to page.
	empty, err := a.Read(ctx, catalogArchivedHost, "", false, nil)
	if err != nil || len(empty.Messages) != 0 || empty.NextCursor != nil {
		t.Fatalf("identity-less row invented history: %+v %v", empty.Messages, err)
	}
	if _, err := a.Read(ctx, catalogArchivedHost, "claude.transcript.anything", false, nil); err == nil {
		t.Fatal("cursor accepted without a native transcript")
	}
}

func TestDesktopCatalogAnchorSwitchMigratesWithoutEmptyListings(t *testing.T) {
	a, _ := catalogFixture(t)
	// Two registrations can share a clock tick on Windows. This scenario
	// specifically needs an older incumbent, not the equal-time tie breaker.
	a.mu.Lock()
	a.registrations[fixtureSession].updated = a.registrations[fixtureSession].updated.Add(-time.Second)
	a.mu.Unlock()
	secondNonce := registerOriginFixture(t, a, "desktop", fixtureOther)
	writeCatalogRecord(t, catalogTestHost, catalogTestEngine)
	a.mu.Lock()
	anchor := a.desktopAnchorLocked()
	a.mu.Unlock()
	if anchor == nil || anchor.nativeID != fixtureOther {
		t.Fatal("newest registration did not become the catalog anchor")
	}
	page := seedCatalog(t, a, fixtureOther, secondNonce, catalogTestListing)
	// Two registered identities (anchor generations share one roster) plus the
	// three listing-only rows.
	if len(page.Sessions) != 5 {
		t.Fatalf("seeded row count = %d", len(page.Sessions))
	}
	// Rotating the anchor generation invalidates the previous catalog binding.
	thirdNonce := registerOriginFixture(t, a, "desktop", fixtureOther)
	if err := a.ValidateAccess(context.Background(), catalogTestHost, secondNonce); err == nil {
		t.Fatal("stale anchor binding survived rotation")
	}
	// A listing fetch that never completes keeps the last observed rows.
	shortCtx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	stale, err := a.List(shortCtx, "")
	if err != nil || len(stale.Sessions) != len(page.Sessions) {
		t.Fatalf("failed fetch emptied or broke the roster: %d %v", len(stale.Sessions), err)
	}
	// The next fetch rides the rotated anchor and completes the migration.
	done := make(chan struct{})
	var (
		final    protocol.SessionPage
		finalErr error
	)
	go func() {
		defer close(done)
		final, finalErr = a.List(context.Background(), "")
	}()
	waitModPending(t, a, fixtureOther)
	if status, _ := bridgeCall(t, a, "pull", envelope{SessionID: fixtureOther, Nonce: secondNonce}); status != http.StatusConflict {
		t.Fatal("stale anchor pulled a catalog command")
	}
	command := pullCatalogCommand(t, a, fixtureOther, thirdNonce, "list_sessions")
	id, _ := command["id"].(string)
	if code, _ := bridgeCall(t, a, "result", envelope{SessionID: fixtureOther, Nonce: thirdNonce,
		Result: &modCommandResult{ID: id, OK: true, Tool: &desktopToolResult{Status: "matched", Text: catalogTestListing}}}); code != http.StatusOK {
		t.Fatalf("migrated listing result rejected: %d", code)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("migrated listing did not finish")
	}
	if finalErr != nil || len(final.Sessions) != len(page.Sessions) {
		t.Fatalf("anchor migration changed the roster: %d %v", len(final.Sessions), finalErr)
	}
	if err := a.ValidateAccess(context.Background(), catalogTestHost, thirdNonce); err != nil {
		t.Fatal("migrated anchor binding was refused")
	}
}

func TestDesktopCatalogWithoutAnchorGoesReadOnlyThenRetires(t *testing.T) {
	a, nonce := catalogFixture(t)
	writeCatalogRecord(t, catalogTestHost, catalogTestEngine)
	seedCatalog(t, a, fixtureSession, nonce, catalogTestListing)
	ctx := context.Background()
	if status, _ := bridgeCall(t, a, "revoke", envelope{SessionID: fixtureSession, Nonce: nonce}); status != http.StatusOK {
		t.Fatal(status)
	}
	access, err := a.CatalogAccess(ctx, catalogTestHost)
	caps := access.Capabilities
	if err != nil || !caps.History || !caps.LazyMessages || caps.IdleSend || caps.Stop || caps.Rename || caps.Archive {
		t.Fatalf("grace row lost its read-only ceiling: %+v %v", caps, err)
	}
	page, err := a.Read(ctx, catalogTestHost, "", false, nil)
	if err != nil || len(page.Messages) != 0 || page.Access == nil || page.Runtime == nil || page.Runtime.Status != "idle" {
		t.Fatalf("grace row history read failed: %+v %v", page.Messages, err)
	}
	if err := a.ValidateAccess(ctx, catalogTestHost, nonce); err == nil {
		t.Fatal("orphan row kept a control binding")
	}
	if _, err := a.Send(ctx, catalogTestHost, "OK", fixtureRow); err == nil {
		t.Fatal("orphan row accepted a send without an anchor")
	}
	if err := a.Stop(ctx, catalogTestHost, "native-turn"); err == nil {
		t.Fatal("orphan row accepted a stop without an anchor")
	}
	if _, err := a.Rename(ctx, catalogTestHost, "renamed"); err == nil {
		t.Fatal("orphan row accepted a rename without an anchor")
	}
	// Once the grace window passes, the rows retire and their loss is disclosed.
	base := time.Now()
	a.mu.Lock()
	a.now = func() time.Time { return base.Add(catalogGrace + time.Second) }
	a.mu.Unlock()
	var dropped []string
	a.onChange = func(id string) { dropped = append(dropped, id) }
	after, err := a.List(context.Background(), "")
	if err != nil || len(after.Sessions) != 0 {
		t.Fatalf("grace rows outlived their anchor: %d %v", len(after.Sessions), err)
	}
	found := false
	for _, id := range dropped {
		if id == catalogTestHost {
			found = true
		}
	}
	if !found {
		t.Fatal("retired row was not disclosed")
	}
	if _, err := a.Read(ctx, catalogTestHost, "", false, nil); err == nil {
		t.Fatal("retired row stayed readable")
	}
}
