package service

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
	"github.com/newo-ether/filo/internal/uploads"
)

// desktopIdleFixture wires the scoped adapter into the private desktop source
// the helper publishes, with one scripted transport answer.
type desktopIdleFixture struct {
	*taskSessionsFixture
	source *privateTaskSource
}

func newDesktopIdleFixture(t *testing.T, shim bool) *desktopIdleFixture {
	t.Helper()
	fixture := newTaskSessionsFixture(t)
	source := &privateTaskSource{TaskSessions: fixture.sessions,
		scope: func(context.Context) (string, error) { return "scope-a", nil },
		shim:  func() bool { return shim }}
	return &desktopIdleFixture{taskSessionsFixture: fixture, source: source}
}

// idleRuntime scripts the persisted native evidence an idle dormant session
// must show before any writer admission.
func idleRuntime(completed string) *protocol.Runtime {
	return &protocol.Runtime{Status: "idle", CompletedTurnID: protocol.Known(&completed)}
}

// primeOwned marks the scripted peer as already created by Filo, which is the
// provenance a dormant Filo-created task carries.
func (fixture *desktopIdleFixture) primeOwned(t *testing.T) {
	t.Helper()
	if _, err := fixture.rpc.Request("thread/start", map[string]any{}); err != nil {
		t.Fatalf("prime owned: %v", err)
	}
}

func desktopBound(ctx context.Context, access protocol.SessionAccess) context.Context {
	return protocol.WithAccessBinding(ctx, access.Binding)
}

// TestDesktopIdleShimDormantFiloCreated covers the repaired gap: a dormant
// task Filo created, idle under native history and served by the shim
// transport, accepts an idle send on its fresh desktop-idle binding.
func TestDesktopIdleShimDormantFiloCreated(t *testing.T) {
	fixture := newDesktopIdleFixture(t, true)
	fixture.primeOwned(t)
	fixture.history.setRuntime(idleRuntime(taskSessionsTurnID))
	ctx := context.Background()

	access, err := fixture.source.Access(ctx, taskSessionsTaskID)
	if err != nil || access.Capabilities.Live || !access.Capabilities.IdleSend ||
		!access.Capabilities.Rename || !access.Capabilities.Archive ||
		len(access.Capabilities.Settings) != 3 || access.Binding == "" {
		t.Fatalf("dormant idle access=%+v err=%v", access, err)
	}
	if err := fixture.source.ValidateAccess(ctx, taskSessionsTaskID, access.Binding); err != nil {
		t.Fatalf("fresh desktop-idle binding rejected: %v", err)
	}
	if err := fixture.source.ValidateAccess(ctx, taskSessionsTaskID, access.Binding+"x"); err == nil {
		t.Fatal("stale desktop-idle binding accepted")
	}

	receipt, err := fixture.source.Send(desktopBound(ctx, access), taskSessionsTaskID, "resume", "client-1")
	if err != nil || receipt.TurnID != taskSessionsTurnID {
		t.Fatalf("dormant idle send receipt=%+v err=%v", receipt, err)
	}
	if fixture.peer.callCount("turn/start") != 1 || fixture.peer.callCount("thread/resume") != 1 {
		t.Fatalf("idle send drove the wrong native calls: %+v", fixture.peer.calls())
	}
	if opens, _ := fixture.factory.counts(); opens != 1 {
		t.Fatalf("idle send opened %d executors, want 1", opens)
	}
}

// TestDesktopIdleShimNativeCreated covers a session the user created in the
// Desktop itself: the peer holds no Filo provenance, so only the exact-task
// idle recovery may allocate the writer that rejoins the shim endpoint. The
// same dormant session renames and archives through the peripheral metadata
// surface before any writer exists.
func TestDesktopIdleShimNativeCreated(t *testing.T) {
	fixture := newDesktopIdleFixture(t, true)
	fixture.factory.allowNativeIdle = true
	fixture.history.setRuntime(idleRuntime(taskSessionsTurnID))
	ctx := context.Background()

	access, err := fixture.source.Access(ctx, taskSessionsTaskID)
	if err != nil || !access.Capabilities.IdleSend {
		t.Fatalf("native dormant access=%+v err=%v", access, err)
	}
	cwd, err := fixture.source.Archive(desktopBound(ctx, access), taskSessionsTaskID)
	if err != nil || cwd != "/fixture" {
		t.Fatalf("dormant archive cwd=%q err=%v", cwd, err)
	}
	renamed, err := fixture.source.Rename(desktopBound(ctx, access), taskSessionsTaskID, "FILO-WRITE-TEST renamed")
	if err != nil || renamed.ID != taskSessionsTaskID {
		t.Fatalf("dormant rename session=%+v err=%v", renamed, err)
	}
	if opens, _ := fixture.factory.counts(); opens != 0 {
		t.Fatalf("dormant management allocated %d writers", opens)
	}

	if _, err := fixture.source.Send(desktopBound(ctx, access), taskSessionsTaskID, "resume", "client-2"); err != nil {
		t.Fatalf("native-created idle send: %v", err)
	}
	if opens, _ := fixture.factory.counts(); opens != 1 {
		t.Fatalf("native-created idle send opened %d executors, want 1", opens)
	}
	if fixture.peer.callCount("turn/start") != 1 {
		t.Fatalf("native-created idle send calls=%+v", fixture.peer.calls())
	}
}

// TestDesktopIdleLegacyDormantReadOnly keeps the legacy auxiliary fallback
// read-only: even with idle native evidence and idle recovery enabled in the
// factory, no write authority and no writer allocation may appear.
func TestDesktopIdleLegacyDormantReadOnly(t *testing.T) {
	fixture := newDesktopIdleFixture(t, false)
	fixture.primeOwned(t)
	fixture.factory.allowNativeIdle = true
	fixture.history.setRuntime(idleRuntime(taskSessionsTurnID))
	ctx := context.Background()

	access, err := fixture.source.Access(ctx, taskSessionsTaskID)
	if err != nil || access.Capabilities.IdleSend || access.Capabilities.Rename ||
		access.Capabilities.Archive || len(access.Capabilities.Settings) != 0 {
		t.Fatalf("legacy dormant acquired write authority: %+v", access)
	}
	if _, err := fixture.source.Send(desktopBound(ctx, access), taskSessionsTaskID, "resume", "client-3"); err == nil {
		t.Fatal("legacy dormant send was admitted")
	}
	if _, err := fixture.source.Archive(desktopBound(ctx, access), taskSessionsTaskID); err == nil {
		t.Fatal("legacy dormant archive was admitted")
	}
	if opens, follows := fixture.factory.counts(); opens != 0 || follows != 0 {
		t.Fatalf("legacy dormant allocated opens=%d follows=%d", opens, follows)
	}
	if fixture.peer.callCount("turn/start") != 0 {
		t.Fatalf("legacy dormant reached the native peer: %+v", fixture.peer.calls())
	}
}

// TestDesktopIdleShimNeedsPositiveEvidence checks the grant fails closed:
// without idle runtime proof, or with a history read failure, the dormant
// projection stays read-only and no mutation is admitted.
func TestDesktopIdleShimNeedsPositiveEvidence(t *testing.T) {
	for _, mode := range []string{"no-runtime", "active", "history-failure"} {
		t.Run(mode, func(t *testing.T) {
			fixture := newDesktopIdleFixture(t, true)
			fixture.primeOwned(t)
			switch mode {
			case "active":
				active := taskSessionsTurnID
				fixture.history.setRuntime(&protocol.Runtime{Status: "idle", ActiveTurnID: &active})
			case "history-failure":
				fixture.history.failReads()
			}
			ctx := context.Background()
			access, err := fixture.source.Access(ctx, taskSessionsTaskID)
			if err != nil || access.Capabilities.IdleSend || access.Capabilities.Archive {
				t.Fatalf("mode=%s access=%+v err=%v", mode, access, err)
			}
			if _, err := fixture.source.Send(desktopBound(ctx, access), taskSessionsTaskID, "resume", "client-4"); err == nil {
				t.Fatalf("mode=%s send was admitted without idle proof", mode)
			}
		})
	}
}

// TestDesktopIdleLiveSessionUnchanged pins the live path: an active session
// still steers on its existing binding and a stale binding is refused, with
// the wrapper neither rebinding nor clearing a live mutation.
func TestDesktopIdleLiveSessionUnchanged(t *testing.T) {
	fixture := newDesktopIdleFixture(t, true)
	ctx := context.Background()
	created, _, err := fixture.sessions.Create(ctx, "first", "client-5", protocol.SessionSettings{})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	access, err := fixture.source.Access(ctx, created.ID)
	if err != nil || !access.Capabilities.Live || access.Capabilities.ActiveSend != "native-steer" ||
		!access.Capabilities.Stop {
		t.Fatalf("live access=%+v err=%v", access, err)
	}
	receipt, err := fixture.source.Send(desktopBound(ctx, access), created.ID, "steer now", "client-6")
	if err != nil || receipt.TurnID != taskSessionsTurnID {
		t.Fatalf("live steer receipt=%+v err=%v", receipt, err)
	}
	if fixture.peer.callCount("turn/steer") != 1 {
		t.Fatalf("live steer calls=%+v", fixture.peer.calls())
	}
	stale := protocol.SessionAccess{Binding: access.Binding + "x"}
	if _, err := fixture.source.Send(desktopBound(ctx, stale), created.ID, "late", "client-7"); err == nil {
		t.Fatal("stale live binding was admitted")
	}
}

// TestDesktopCapabilitySourceFollowsTransport checks the /v1/info ceiling:
// only the shim transport advertises idle send and attachments, and the legacy
// fallback keeps every other advertised capability of the desktop ceiling.
func TestDesktopCapabilitySourceFollowsTransport(t *testing.T) {
	ceiling := desktopSourceCapabilities(true)
	shimCaps, err := desktopCapabilitySource(func() bool { return true })(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(shimCaps, ceiling) {
		t.Fatalf("shim ceiling %+v diverges from %+v", shimCaps, ceiling)
	}
	for name, shim := range map[string]func() bool{"legacy": func() bool { return false }, "absent": nil} {
		caps, err := desktopCapabilitySource(shim)(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if caps.IdleSend || caps.Uploads {
			t.Fatalf("%s ceiling advertises idle send or attachments: %+v", name, caps)
		}
		caps.IdleSend = true
		caps.Uploads = true
		if !reflect.DeepEqual(caps, ceiling) {
			t.Fatalf("%s ceiling %+v diverges beyond idleSend/uploads from %+v", name, caps, ceiling)
		}
	}
}

// TestDesktopIdleAdapterWiring checks the assembled adapter carries the
// transport answer into both the session source and the capability ceiling.
func TestDesktopIdleAdapterWiring(t *testing.T) {
	fixture := newTaskSessionsFixture(t)
	store, err := uploads.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	adapter := privateDesktopAdapter(fixture.sessions,
		func(context.Context) (string, error) { return "scope-a", nil },
		func(context.Context) (protocol.AccountUsage, error) { return protocol.AccountUsage{}, nil },
		func() AdapterStatus { return AdapterStatus{State: "connected"} },
		func() bool { return true }, store)
	if adapter.CapabilitySource == nil || adapter.Sessions == nil || adapter.Uploads != store {
		t.Fatal("desktop adapter lost its source or upload store")
	}
	if !adapter.Capabilities.Uploads {
		t.Fatal("desktop adapter static ceiling lost attachments")
	}
	caps, err := adapter.CapabilitySource(context.Background())
	if err != nil || !caps.IdleSend || !caps.Uploads {
		t.Fatalf("wired adapter capabilities=%+v err=%v", caps, err)
	}
	source, ok := adapter.Sessions.(*privateTaskSource)
	if !ok || source.shim == nil || !source.shim() || source.uploads != store {
		t.Fatal("wired desktop source lost the transport answer or the upload store")
	}
}

// rowFixture scripts one dormant catalog row plus one already-active row.
func rowFixture(t *testing.T, shim bool) (*desktopIdleFixture, protocol.SessionPage) {
	t.Helper()
	fixture := newDesktopIdleFixture(t, shim)
	active := "active"
	fixture.history.catalogRows(
		protocol.Session{ID: taskSessionsTaskID, Title: protocol.Text("dormant row")},
		protocol.Session{ID: "33333333-3333-4333-8333-333333333333", Title: protocol.Text("active row"),
			Status: protocol.Known(&active)},
	)
	page, err := fixture.source.List(context.Background(), "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(page.Sessions) != 2 {
		t.Fatalf("list rows=%d", len(page.Sessions))
	}
	return fixture, page
}

func rowBinding(page protocol.SessionPage, id string) string {
	for _, row := range page.Sessions {
		if row.ID == id && row.Access != nil {
			return row.Access.Binding
		}
	}
	return ""
}

// TestDesktopIdleListRowsDeclareIdle pins the client contract: under the shim
// transport a dormant catalog row carries the write affordances and the very
// binding a mutation recomputes, without any per-row native read. An already
// active row keeps the untouched projection, and the legacy fallback leaves
// every row without an access decoration.
func TestDesktopIdleListRowsDeclareIdle(t *testing.T) {
	fixture, page := rowFixture(t, true)
	dormant := page.Sessions[0]
	if dormant.ID != taskSessionsTaskID || dormant.Access == nil {
		t.Fatalf("dormant row undecorated: %+v", dormant)
	}
	caps := dormant.Access.Capabilities
	if !caps.IdleSend || !caps.Rename || !caps.Archive || !caps.Uploads || caps.Live || caps.Stop ||
		caps.ActiveSend != "unsupported" || len(caps.Settings) != 3 {
		t.Fatalf("dormant row caps=%+v", caps)
	}
	if want := desktopIdleBinding(fixture.sessions, taskSessionsTaskID); dormant.Access.Binding != want {
		t.Fatalf("dormant row binding diverges from the mutation grant")
	}
	// Validation re-proves the evidence, so script the idle state first; the
	// decoration above must never depend on a native read.
	fixture.primeOwned(t)
	fixture.history.setRuntime(idleRuntime(taskSessionsTurnID))
	if err := fixture.source.ValidateAccess(context.Background(), taskSessionsTaskID, dormant.Access.Binding); err != nil {
		t.Fatalf("row binding failed validation: %v", err)
	}
	active := page.Sessions[1]
	if active.ID != "33333333-3333-4333-8333-333333333333" {
		t.Fatalf("row order changed: %+v", active)
	}
	if active.Access != nil {
		t.Fatalf("active row was decorated: %+v", active.Access)
	}

	_, legacyPage := rowFixture(t, false)
	for _, row := range legacyPage.Sessions {
		if row.Access != nil {
			t.Fatalf("legacy row %s was decorated: %+v", row.ID, row.Access)
		}
	}
}

// TestDesktopIdleRowBindingMutations covers the end-to-end client path: a
// binding taken straight from a list row drives send, archive and rename with
// no prior page fetch. Evidence stays mandatory: the mutation re-proves idle
// state natively before any writer opens.
func TestDesktopIdleRowBindingMutations(t *testing.T) {
	ctx := context.Background()

	send := newDesktopIdleFixture(t, true)
	send.primeOwned(t)
	send.history.setRuntime(idleRuntime(taskSessionsTurnID))
	send.history.catalogRows(protocol.Session{ID: taskSessionsTaskID, Title: protocol.Text("dormant row")})
	sendPage, err := send.source.List(ctx, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	binding := rowBinding(sendPage, taskSessionsTaskID)
	if binding == "" {
		t.Fatal("dormant row lost its binding")
	}
	receipt, err := send.source.Send(desktopBound(ctx, protocol.SessionAccess{Binding: binding}),
		taskSessionsTaskID, "resume", "client-row-1")
	if err != nil || receipt.TurnID != taskSessionsTurnID {
		t.Fatalf("row-binding send receipt=%+v err=%v", receipt, err)
	}
	if opens, _ := send.factory.counts(); opens != 1 {
		t.Fatalf("row-binding send opened %d executors, want 1", opens)
	}

	archive := newDesktopIdleFixture(t, true)
	archive.history.setRuntime(idleRuntime(taskSessionsTurnID))
	archive.history.catalogRows(protocol.Session{ID: taskSessionsTaskID, Title: protocol.Text("dormant row")})
	archivePage, err := archive.source.List(ctx, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	archiveBinding := rowBinding(archivePage, taskSessionsTaskID)
	cwd, err := archive.source.Archive(desktopBound(ctx, protocol.SessionAccess{Binding: archiveBinding}),
		taskSessionsTaskID)
	if err != nil || cwd != "/fixture" {
		t.Fatalf("row-binding archive cwd=%q err=%v", cwd, err)
	}
	if err := archive.source.ValidateAccess(ctx, taskSessionsTaskID, archiveBinding); err != nil {
		t.Fatalf("row binding failed validation before rename: %v", err)
	}
	renamed, err := archive.source.Rename(desktopBound(ctx, protocol.SessionAccess{Binding: archiveBinding}),
		taskSessionsTaskID, "FILO-WRITE-TEST renamed")
	if err != nil || renamed.ID != taskSessionsTaskID {
		t.Fatalf("row-binding rename session=%+v err=%v", renamed, err)
	}
	if opens, _ := archive.factory.counts(); opens != 0 {
		t.Fatalf("row-binding management allocated %d writers", opens)
	}
}

// TestDesktopIdleRowBindingFailsClosed keeps the optimistic declaration honest:
// without native idle evidence the row binding is refused with the explicit
// idle error, and once the transport falls back to legacy the same binding is
// refused too. No writer opens and the native peer is never reached.
func TestDesktopIdleRowBindingFailsClosed(t *testing.T) {
	ctx := context.Background()

	noEvidence := newDesktopIdleFixture(t, true)
	noEvidence.primeOwned(t)
	noEvidence.history.catalogRows(protocol.Session{ID: taskSessionsTaskID, Title: protocol.Text("dormant row")})
	noEvidencePage, err := noEvidence.source.List(ctx, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	stale := rowBinding(noEvidencePage, taskSessionsTaskID)
	if stale == "" {
		t.Fatal("optimistic row lost its binding")
	}
	if _, err := noEvidence.source.Send(desktopBound(ctx, protocol.SessionAccess{Binding: stale}),
		taskSessionsTaskID, "resume", "client-row-2"); err == nil ||
		!strings.Contains(err.Error(), "Idle session access") {
		t.Fatalf("row binding without evidence: err=%v", err)
	}
	if err := noEvidence.source.IdleBindingMismatch(ctx, taskSessionsTaskID, stale); err == nil {
		t.Fatal("IdleBindingMismatch stayed silent on a refused idle grant")
	}
	if opens, _ := noEvidence.factory.counts(); opens != 0 {
		t.Fatalf("refused row binding opened %d executors", opens)
	}

	legacy := newDesktopIdleFixture(t, false)
	legacy.primeOwned(t)
	legacy.history.setRuntime(idleRuntime(taskSessionsTurnID))
	idleBinding := desktopIdleBinding(legacy.sessions, taskSessionsTaskID)
	if _, err := legacy.source.Send(desktopBound(ctx, protocol.SessionAccess{Binding: idleBinding}),
		taskSessionsTaskID, "resume", "client-row-3"); err == nil ||
		!strings.Contains(err.Error(), "Idle session access") {
		t.Fatalf("legacy transport accepted an idle binding: err=%v", err)
	}
	if opens, follows := legacy.factory.counts(); opens != 0 || follows != 0 {
		t.Fatalf("legacy accepted a writer: opens=%d follows=%d", opens, follows)
	}
	if legacy.peer.callCount("turn/start") != 0 {
		t.Fatalf("legacy row binding reached the native peer: %+v", legacy.peer.calls())
	}
}
