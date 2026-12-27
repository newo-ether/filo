package codexshim

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestFilterDesktopArguments(t *testing.T) {
	args := []string{
		"--listen", "ws://127.0.0.1:1", "--stdio",
		"--ws-auth", "capability-token", "--ws-token-file", "stale",
		"--ws-token-sha256=abc", "--ws-shared-secret-file", "secret",
		"--ws-issuer=issuer", "--ws-audience", "aud", "--ws-max-clock-skew-seconds", "5",
		"--startup-oauth", "--startup-sign-out",
		"--startup-client-info", `{"name":"codex_desktop"}`,
		"--custom", "value", "--debug",
	}
	kept := FilterDesktopArguments(args)
	want := []string{"--custom", "value", "--debug"}
	if !reflect.DeepEqual(kept, want) {
		t.Fatalf("kept = %q, want %q", kept, want)
	}
	if empty := FilterDesktopArguments(nil); len(empty) != 0 {
		t.Fatalf("empty input kept %q", empty)
	}
}

func TestStartupModeInvocationRoutesToPassthrough(t *testing.T) {
	// Desktop phase 1: the restricted --startup-oauth process. Bridging it
	// would leave configRequirements/read unanswered, so it must pass through.
	phase1 := []string{"-c", "features.code_mode_host=true", "app-server",
		"--analytics-default-enabled", "--startup-oauth",
		"--startup-client-info", `{"name":"codex_desktop"}`}
	if !startupModeInvocation(phase1) {
		t.Fatal("startup-oauth invocation must route to passthrough")
	}
	configPrint := []string{"app-server", "--print-startup-config"}
	if !startupModeInvocation(configPrint) {
		t.Fatal("print-startup-config invocation must route to passthrough")
	}
	signOut := []string{"app-server", "--startup-sign-out",
		"--startup-client-info", `{"name":"codex_desktop"}`}
	if !startupModeInvocation(signOut) {
		t.Fatal("startup-sign-out invocation must route to passthrough")
	}
	// Desktop phase 2: the ordinary session process. It carries no startup
	// flag and must take the bridge path.
	session := []string{"-c", "features.code_mode_host=true", "app-server",
		"--analytics-default-enabled", "-c", "features.prefer_mxc=true"}
	if startupModeInvocation(session) {
		t.Fatal("ordinary session invocation must not route to passthrough")
	}
	if startupModeInvocation(nil) {
		t.Fatal("nil arguments must not route to passthrough")
	}
}

func TestChildEnvironmentStripsRecursionVariables(t *testing.T) {
	environ := []string{
		"PATH=C:\\bin",
		"CODEX_CLI_PATH=C:\\shim.exe",
		"codeX_cli_path=C:\\shim.exe",
		"CODEX_WINDOWS_SANDBOX_PACKAGE_FAMILY=OpenAI.Codex_2p2nqsd0c76g0",
		"CODEX_WINDOWS_SANDBOX_PROXY_PORTS=1234",
		"CODEX_APP_RUNTIME_CLI_PATH=C:\\shim.exe",
		"codeX_app_runtime_cli_path=C:\\shim.exe",
		"CODEX_APP_SERVER_LISTEN=ws://127.0.0.1:1",
		"CODEX_HOME=C:\\home",
		"LOCALAPPDATA=C:\\users\\test",
	}
	kept := childEnvironment(environ)
	want := []string{"PATH=C:\\bin", "CODEX_HOME=C:\\home", "LOCALAPPDATA=C:\\users\\test"}
	if !reflect.DeepEqual(kept, want) {
		t.Fatalf("kept = %q, want %q", kept, want)
	}
}

func TestResolveRealCodexOverride(t *testing.T) {
	directory := t.TempDir()
	fake := filepath.Join(directory, codexName())
	if err := os.WriteFile(fake, []byte("MZ"), 0o700); err != nil {
		t.Fatal(err)
	}
	path, err := ResolveRealCodex([]string{"FILO_CODEX_REAL=" + fake})
	if err != nil {
		t.Fatalf("override rejected: %v", err)
	}
	// Windows EvalSymlinks may expand an 8.3 short path from t.TempDir().
	want, err := filepath.EvalSymlinks(fake)
	if err != nil {
		t.Fatal(err)
	}
	if path != want {
		t.Fatalf("resolved %q, want %q", path, want)
	}

	_, err = ResolveRealCodex([]string{"FILO_CODEX_REAL=" + filepath.Join(directory, "missing.exe")})
	if err == nil {
		t.Fatal("override accepted a missing executable")
	}

	misnamed := filepath.Join(directory, "codex.txt")
	if err := os.WriteFile(misnamed, []byte("MZ"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = ResolveRealCodex([]string{"FILO_CODEX_REAL=" + misnamed})
	if err == nil {
		t.Fatal("override accepted a wrongly named executable")
	}
}

func TestRuntimeRecordRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), RuntimeFileName)
	record := RuntimeRecord{
		Port: 4321, Token: strings.Repeat("ab", 32), PID: 42,
		CodexPath: filepath.Join(t.TempDir(), codexName()), StartedAt: "2026-12-10T00:00:00Z",
	}
	if err := WriteRuntime(path, record); err != nil {
		t.Fatal(err)
	}
	got, err := Discover(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != record {
		t.Fatalf("round trip changed the record: %+v", got)
	}
	if want := "ws://127.0.0.1:4321"; got.URL() != want {
		t.Fatalf("URL = %q, want %q", got.URL(), want)
	}
	if err := RemoveRuntime(path); err != nil {
		t.Fatal(err)
	}
	if err := RemoveRuntime(path); err != nil {
		t.Fatalf("removing an absent record must be tolerated: %v", err)
	}
	if _, err := Discover(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Discover after removal = %v, want fs.ErrNotExist", err)
	}
	if err := WriteRuntime("relative.json", record); err == nil {
		t.Fatal("WriteRuntime accepted a relative path")
	}
}

func TestDiscoverRejectsInvalidRecords(t *testing.T) {
	valid := RuntimeRecord{
		Port: 4321, Token: strings.Repeat("cd", 32), PID: 7,
		CodexPath: filepath.Join(t.TempDir(), codexName()), StartedAt: "2026-12-10T00:00:00Z",
	}
	breakers := map[string]func(*RuntimeRecord){
		"port":      func(r *RuntimeRecord) { r.Port = 0 },
		"token":     func(r *RuntimeRecord) { r.Token = "nope" },
		"pid":       func(r *RuntimeRecord) { r.PID = -1 },
		"codexPath": func(r *RuntimeRecord) { r.CodexPath = "codex.exe" },
		"startedAt": func(r *RuntimeRecord) { r.StartedAt = "yesterday" },
	}
	for name, breakRecord := range breakers {
		t.Run(name, func(t *testing.T) {
			broken := valid
			breakRecord(&broken)
			path := filepath.Join(t.TempDir(), RuntimeFileName)
			if err := WriteRuntime(path, broken); err != nil {
				t.Fatal(err)
			}
			if _, err := Discover(path); err == nil {
				t.Fatalf("Discover accepted a record with an invalid %s", name)
			}
		})
	}
	path := filepath.Join(t.TempDir(), RuntimeFileName)
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Discover(path); err == nil {
		t.Fatal("Discover accepted a non-JSON record")
	}
}

func TestJoinWithoutRuntimeFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent.json")
	_, err := Join(context.Background(), path, time.Second)
	if !errors.Is(err, ErrNoRuntimeFile) {
		t.Fatalf("Join = %v, want ErrNoRuntimeFile", err)
	}
}

func TestReservePort(t *testing.T) {
	port, err := ReservePort()
	if err != nil {
		t.Fatal(err)
	}
	if port < 1 || port > 65535 {
		t.Fatalf("ReservePort returned %d", port)
	}
}

// writeFakeCodex writes a file named codex.exe under dir and returns its path.
func writeFakeCodex(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, codexName())
	if err := os.WriteFile(path, []byte("MZ"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestResolvePrefersAppxBundleOverStandalone verifies the Desktop bundle wins
// whenever the package manager reports it, even when newer standalone releases
// exist under the user profile.
func TestResolvePrefersAppxBundleOverStandalone(t *testing.T) {
	if !isWindows() {
		t.Skip("the appx candidate path is Windows-only")
	}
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

	path, err := resolveRealCodex(nil, func() []string { return nil })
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
	path, err = resolveRealCodex(nil, func() []string { return nil })
	if err != nil {
		t.Fatalf("resolve failed after appx error: %v", err)
	}
	if path != want {
		t.Fatalf("resolved %q, want the newest standalone %q", path, want)
	}
}
