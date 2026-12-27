package claude

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDesktopIdentityLinuxProfile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "windows"))
	path := func(dir string) string {
		return filepath.Join(dir, "Claude-3p", "claude-code-sessions", "profile", "account", fixtureHostSession+".json")
	}
	writeDesktopIdentityFixture(t, path(os.Getenv("LOCALAPPDATA")), fixtureHostSession, fixtureSession)
	for _, xdg := range []string{"", filepath.Join(home, "config custom")} {
		t.Setenv("XDG_CONFIG_HOME", xdg)
		if resolveDesktopIdentity(context.Background(), fixtureSession) != nil {
			t.Fatal("read metadata outside the active config root")
		}
		dir := xdg
		if dir == "" {
			dir = filepath.Join(home, ".config")
		}
		record := path(dir)
		writeDesktopIdentityFixture(t, record, fixtureHostSession, fixtureSession)
		got := resolveDesktopIdentity(context.Background(), fixtureSession)
		if got == nil || got.path != record {
			t.Fatalf("native record not found in %q", dir)
		}
	}
	t.Setenv("XDG_CONFIG_HOME", "relative")
	if resolveDesktopIdentity(context.Background(), fixtureSession) != nil {
		t.Fatal("relative configuration accepted")
	}
}

func TestDesktopMetadataRejectsLinkedStore(t *testing.T) {
	for _, part := range []string{"Claude-3p", "Claude-3p/claude-code-sessions"} {
		t.Run(part, func(t *testing.T) {
			identity := desktopIdentityFixture(t)
			dir := t.TempDir()
			link := filepath.Join(dir, part)
			if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(desktopDataDir(), part), link); err != nil {
				t.Fatal(err)
			}
			t.Setenv("XDG_CONFIG_HOME", dir)
			if resolveDesktopIdentity(context.Background(), identity.engineID) != nil {
				t.Fatal("linked store accepted")
			}
		})
	}
}
