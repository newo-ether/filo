package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/newo-ether/filo/internal/protocol"
)

// threadCatalogRow is one scripted catalog thread of a default workspace test.
type threadCatalogRow struct {
	cwd      string
	archived int
	stamp    int
}

// newThreadCatalog writes one catalog database the way the native account
// persists it: a state.sqlite with the threads table OpenDatabase validates.
func newThreadCatalog(t *testing.T, home string, rows ...threadCatalogRow) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(home, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE threads (id TEXT PRIMARY KEY, name TEXT, title TEXT, cwd TEXT, updated_at INTEGER, archived INTEGER, rollout_path TEXT, model TEXT, reasoning_effort TEXT)`); err != nil {
		t.Fatal(err)
	}
	for index, row := range rows {
		if _, err := db.Exec(`INSERT INTO threads (id, cwd, updated_at, archived) VALUES (?, ?, ?, ?)`,
			fmt.Sprintf("thread-%d", index), row.cwd, row.stamp, row.archived); err != nil {
			t.Fatal(err)
		}
	}
}

// TestWorkspaceUsableGuardsProtectedLocations pins the working-directory
// guard: only an absolute path outside every protected prefix that still
// exists as a directory may host a new session, and a same-named folder
// outside the protected roots stays usable.
func TestWorkspaceUsableGuardsProtectedLocations(t *testing.T) {
	dir := t.TempDir()
	if !workspaceUsable(dir) {
		t.Fatal("an existing plain directory was refused")
	}
	if workspaceUsable(`relative\workspace`) {
		t.Fatal("a relative path was usable")
	}
	if workspaceUsable(filepath.Join(dir, "missing")) {
		t.Fatal("a missing directory was usable")
	}
	for _, excluded := range []string{`C:\Windows`, `c:\windows\system32`, `C:\ProgramData`, `C:\Program Files`} {
		if workspaceUsable(excluded) {
			t.Fatalf("protected location usable: %s", excluded)
		}
	}
	nested := filepath.Join(dir, "Program Files")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if !workspaceUsable(nested) {
		t.Fatal("a same-named folder outside the protected root was refused")
	}
}

// TestNewDefaultWorkspacePrefersTheNewestUsableThread proves the resolver
// walks live threads from newest to oldest and skips protected, missing and
// archived rows instead of ever landing a new session in them.
func TestNewDefaultWorkspacePrefersTheNewestUsableThread(t *testing.T) {
	home := t.TempDir()
	workdir := t.TempDir()
	newThreadCatalog(t, home,
		threadCatalogRow{cwd: `C:\Windows\System32`, stamp: 300},
		threadCatalogRow{cwd: filepath.Join(home, "gone"), stamp: 200},
		threadCatalogRow{cwd: workdir, stamp: 100},
		threadCatalogRow{cwd: `C:\ProgramData\codex`, archived: 1, stamp: 400},
	)
	resolve := newDefaultWorkspace(func(context.Context) (string, error) { return home, nil })
	got, err := resolve(context.Background())
	if err != nil || got != workdir {
		t.Fatalf("resolve = %q %v, want the newest usable thread directory %q", got, err, workdir)
	}
}

// TestNewDefaultWorkspaceFallsBackWhenNoThreadQualifies covers the tail of the
// chain: with no live usable thread the Codex documents folder wins when it
// exists, and the user profile closes the chain.
func TestNewDefaultWorkspaceFallsBackWhenNoThreadQualifies(t *testing.T) {
	home := t.TempDir()
	newThreadCatalog(t, home,
		threadCatalogRow{cwd: `C:\Windows\System32`, stamp: 300},
		threadCatalogRow{cwd: filepath.Join(home, "gone"), stamp: 200},
		threadCatalogRow{cwd: `C:\ProgramData\codex`, archived: 1, stamp: 400},
	)
	resolve := newDefaultWorkspace(func(context.Context) (string, error) { return home, nil })
	got, err := resolve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want, ok := codexDocumentWorkspace(); ok {
		if got != want {
			t.Fatalf("resolve = %q, want the documents folder %q", got, want)
		}
		return
	}
	profile, err := os.UserHomeDir()
	if err != nil || got != profile {
		t.Fatalf("resolve = %q, want the user profile %q (%v)", got, profile, err)
	}
}

// TestNewDefaultWorkspaceReportsHomeFailure keeps a failing native home
// visible instead of silently dropping the creation to the native default.
func TestNewDefaultWorkspaceReportsHomeFailure(t *testing.T) {
	resolve := newDefaultWorkspace(func(context.Context) (string, error) { return "", errors.New("no native home") })
	if _, err := resolve(context.Background()); err == nil {
		t.Fatal("home failure was swallowed")
	}
}

// TestScopedCreationStartsInTheResolvedWorkspace pins the create wiring: the
// resolved workspace is the only cwd one thread/start may name, and a failed
// resolution leaves the native executor default untouched.
func TestScopedCreationStartsInTheResolvedWorkspace(t *testing.T) {
	t.Run("resolved", func(t *testing.T) {
		fixture := newTaskSessionsFixture(t)
		fixture.sessions.SetDefaultWorkspace(func(context.Context) (string, error) { return "/resolved-workspace", nil })
		if _, _, err := fixture.sessions.Create(context.Background(), "hello", "client", protocol.SessionSettings{}); err != nil {
			t.Fatal(err)
		}
		starts := fixture.peer.callsFor("thread/start")
		if len(starts) != 1 {
			t.Fatalf("thread starts = %d", len(starts))
		}
		if got := taskSessionsParams(t, starts[0]); !strings.Contains(got, `"cwd":"/resolved-workspace"`) {
			t.Fatalf("thread/start params = %s", got)
		}
	})
	t.Run("failed-resolution", func(t *testing.T) {
		fixture := newTaskSessionsFixture(t)
		fixture.sessions.SetDefaultWorkspace(func(context.Context) (string, error) { return "", errors.New("no workspace") })
		if _, _, err := fixture.sessions.Create(context.Background(), "hello", "client", protocol.SessionSettings{}); err != nil {
			t.Fatal(err)
		}
		starts := fixture.peer.callsFor("thread/start")
		if len(starts) != 1 {
			t.Fatalf("thread starts = %d", len(starts))
		}
		if got := taskSessionsParams(t, starts[0]); strings.Contains(got, "cwd") {
			t.Fatalf("thread/start params = %s, want the native default", got)
		}
	})
}