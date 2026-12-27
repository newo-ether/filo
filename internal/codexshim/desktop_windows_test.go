package codexshim

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestWindowsPackageRedirectAndOriginalCache(t *testing.T) {
	home := t.TempDir()
	local := filepath.Join(home, "AppData", "Local")
	redirected := filepath.Join(local, "Packages", "OpenAI.Codex_test", "LocalCache", "Local")
	if err := os.MkdirAll(filepath.Join(redirected, "Filo"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("USERPROFILE", home)
	for _, base := range []string{local, redirected, ""} {
		t.Setenv("LOCALAPPDATA", base)
		expected := base
		if expected == "" {
			expected = local
		}
		path, err := DefaultRuntimePath()
		if err != nil || path != filepath.Join(expected, "Filo", RuntimeFileName) {
			t.Fatal(path, err)
		}
		want := []string{filepath.Join(local, "Filo", RuntimeFileName), filepath.Join(redirected, "Filo", RuntimeFileName)}
		if got := CandidateRuntimePaths(); !slices.Equal(got, want) {
			t.Fatalf("paths %q, want %q", got, want)
		}
	}
}

// TestResolvePrefersAppxBundleOverStandalone verifies the Desktop bundle wins
// whenever the package manager reports it, even when newer standalone releases
// exist under the user profile.
func TestResolvePrefersAppxBundleOverStandalone(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	t.Setenv("ProgramFiles", filepath.Join(t.TempDir(), "Program Files"))
	older := writeFakeCodex(t, filepath.Join(home, ".codex", "packages", "standalone",
		"releases", "0.1.0", "bin"))
	newer := writeFakeCodex(t, filepath.Join(home, ".codex", "packages", "standalone",
		"releases", "0.2.0", "bin"))
	_ = older
	_ = newer
	bundle := writeFakeCodex(t, filepath.Join(t.TempDir(), "Codex", "app", "resources"))

	previous := appxInstallLocation
	appxInstallLocation = func() (string, error) {
		return filepath.Dir(filepath.Dir(filepath.Dir(bundle))), nil
	}
	defer func() { appxInstallLocation = previous }()

	path, err := ResolveRealCodex(nil)
	if err != nil {
		t.Fatalf("resolve failed: %v", err)
	}
	want, err := filepath.EvalSymlinks(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if path != want {
		t.Fatalf("resolved %q, want the appx bundle %q", path, want)
	}
}

// TestResolveFallsBackToNewestStandalone verifies that an appx lookup failure
// or absence drops through to the newest usable standalone release.
func TestResolveFallsBackToNewestStandalone(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	t.Setenv("ProgramFiles", filepath.Join(t.TempDir(), "Program Files"))
	older := writeFakeCodex(t, filepath.Join(home, ".codex", "packages", "standalone",
		"releases", "0.1.0", "bin"))
	newer := writeFakeCodex(t, filepath.Join(home, ".codex", "packages", "standalone",
		"releases", "0.2.0", "bin"))
	// Force the modtimes apart so "newest" is deterministic.
	if err := os.Chtimes(older, time.Now(), time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	previous := appxInstallLocation
	appxInstallLocation = func() (string, error) { return "", nil }
	defer func() { appxInstallLocation = previous }()

	path, err := ResolveRealCodex(nil)
	if err != nil {
		t.Fatalf("resolve failed: %v", err)
	}
	want, err := filepath.EvalSymlinks(newer)
	if err != nil {
		t.Fatal(err)
	}
	if path != want {
		t.Fatalf("resolved %q, want the newest standalone %q", path, want)
	}

	appxInstallLocation = func() (string, error) { return "", errors.New("package manager offline") }
	path, err = ResolveRealCodex(nil)
	if err != nil {
		t.Fatalf("resolve failed after appx error: %v", err)
	}
	if path != want {
		t.Fatalf("resolved %q, want the newest standalone %q", path, want)
	}
}
