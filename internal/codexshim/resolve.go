package codexshim

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// realCodexOverride is the explicit absolute-path override an installer or an
// operator may pin. It is checked before every automatic candidate.
const realCodexOverride = "FILO_CODEX_REAL"

// ResolveRealCodex locates the native codex executable the shim forwards to.
// The Desktop bundle wins because its app-server protocol matches the running
// Desktop exactly; independently installed releases and PATH are fallbacks for
// machines where the bundle is not launchable. The bundle itself is located
// through the package manager first, because WindowsApps denies directory
// listing to ordinary users and the glob below usually finds nothing there.
func ResolveRealCodex(environ []string) (string, error) {
	return resolveRealCodex(environ, desktopBundleCandidates)
}

func resolveRealCodex(environ []string, desktopCandidates func() []string) (string, error) {
	if value := envValue(environ, realCodexOverride); value != "" {
		if path, err := validateCodexExecutable(value); err == nil {
			return path, nil
		}
		return "", errors.New("FILO_CODEX_REAL does not name a usable Codex executable")
	}
	bundle := appxBundledCandidates()
	bundle = append(bundle, desktopCandidates()...)
	for _, candidate := range bundle {
		if path, err := validateCodexExecutable(candidate); err == nil {
			return path, nil
		}
	}
	// Independently installed releases: the newest usable one wins.
	var best string
	var bestStamp int64
	for _, candidate := range standaloneReleaseCandidates() {
		path, err := validateCodexExecutable(candidate)
		if err != nil {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		stamp := info.ModTime().UnixNano()
		if best == "" || stamp >= bestStamp {
			best, bestStamp = path, stamp
		}
	}
	if best != "" {
		return best, nil
	}
	if path, err := exec.LookPath(codexName()); err == nil {
		if validated, verifyErr := validateCodexExecutable(path); verifyErr == nil {
			return validated, nil
		}
	}
	return "", errors.New("No usable native Codex executable was found")
}

func codexName() string {
	if isWindows() {
		return "codex.exe"
	}
	return "codex"
}

// appxInstallLocation resolves the installed Codex Desktop package location
// through the package manager. Tests replace it.
var appxInstallLocation = queryAppxInstallLocation

// appxBundledCandidates asks the package manager where the Desktop bundle
// lives and returns its bundled executable path, if the package is present.
func appxBundledCandidates() []string {
	if !isWindows() {
		return nil
	}
	location, err := appxInstallLocation()
	if err != nil || location == "" {
		return nil
	}
	return []string{filepath.Join(location, "app", "resources", codexName())}
}

// queryAppxInstallLocation runs one bounded PowerShell query for the
// OpenAI.Codex package and returns its install location, or an empty string
// when the package is absent. The query is exact-name, so the separate
// CodexPrimaryRuntime package never matches.
func queryAppxInstallLocation() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		"$p = Get-AppxPackage -Name 'OpenAI.Codex' | Select-Object -First 1; if ($p) { $p.InstallLocation }")
	var stdout bytes.Buffer
	command.Stdout = &stdout
	if err := command.Run(); err != nil {
		return "", err
	}
	return strings.TrimSpace(stdout.String()), nil
}

// desktopBundleCandidates globs the installed MSIX bundle directories. Several
// versions can be present during an update; every match is offered and the
// newest usable one wins.
func desktopBundleCandidates() []string {
	if !isWindows() {
		return nativeDesktopCandidates()
	}
	programFiles := os.Getenv("ProgramFiles")
	if programFiles == "" {
		programFiles = `C:\Program Files`
	}
	matches, _ := filepath.Glob(filepath.Join(programFiles, "WindowsApps",
		"OpenAI.Codex_*", "app", "resources", codexName()))
	sort.Strings(matches)
	return matches
}

// standaloneReleaseCandidates globs the per-user package releases.
func standaloneReleaseCandidates() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	matches, _ := filepath.Glob(filepath.Join(home, ".codex", "packages", "standalone",
		"releases", "*", "bin", codexName()))
	sort.Strings(matches)
	return matches
}

// validateCodexExecutable accepts one absolute, regular, correctly named file.
func validateCodexExecutable(candidate string) (string, error) {
	if !filepath.IsAbs(candidate) {
		return "", errors.New("Not an absolute path")
	}
	path, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		// WindowsApps denies the handle access EvalSymlinks needs even though
		// the bundled executable is launchable, so a failed evaluation must
		// not disqualify the candidate; validate the original path instead.
		path = candidate
	}
	if (isWindows() && !strings.EqualFold(filepath.Base(path), codexName())) || (!isWindows() && filepath.Base(path) != codexName()) {
		return "", errors.New("Not a Codex executable")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || (!isWindows() && info.Mode()&0111 == 0) {
		return "", errors.New("Not a regular file")
	}
	return path, nil
}

// envValue reads one environment entry, case-insensitively on Windows.
func envValue(environ []string, name string) string {
	for _, entry := range environ {
		key, value, found := strings.Cut(entry, "=")
		if !found {
			continue
		}
		if key == name || (isWindows() && strings.EqualFold(key, name)) {
			return value
		}
	}
	return ""
}
