package codexshim

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// realCodexOverride is the explicit absolute-path override an installer or an
// operator may pin. It is checked before every automatic candidate.
const realCodexOverride = "FILO_CODEX_REAL"

// ResolveRealCodex delegates native bundle discovery and fallback policy to the host.
func ResolveRealCodex(environ []string) (string, error) {
	if value := envValue(environ, realCodexOverride); value != "" {
		if path, err := validateCodexExecutable(value); err == nil {
			return path, nil
		}
		return "", errors.New("FILO_CODEX_REAL does not name a usable Codex executable")
	}

	return resolveDesktopBundle(nativeDesktopCandidates())
}

func resolveDesktopBundle(candidates []string) (string, error) {
	for _, candidate := range candidates {
		if path, err := validateCodexExecutable(candidate); err == nil {
			return path, nil
		}
	}
	return desktopFallback()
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
	if !sameName(filepath.Base(path), codexName) {
		return "", errors.New("Not a Codex executable")
	}
	info, err := os.Stat(path)
	if err != nil || !executableMode(info.Mode()) {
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
		if sameName(key, name) {
			return value
		}
	}
	return ""
}
