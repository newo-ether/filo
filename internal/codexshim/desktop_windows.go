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

const codexName = "codex.exe"

func sameName(a, b string) bool            { return strings.EqualFold(a, b) }
func executableMode(mode os.FileMode) bool { return mode.IsRegular() }

// MSIX redirects the desktop's LOCALAPPDATA. A process outside its package
// can see that same directory through the user's LocalCache subtree.
func runtimeBase() string {
	if base := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(base) {
		return base
	}
	if profile := os.Getenv("USERPROFILE"); filepath.IsAbs(profile) {
		return filepath.Join(profile, "AppData", "Local")
	}
	return ""
}

func additionalRuntimeDirs() []string {
	profile := os.Getenv("USERPROFILE")
	if !filepath.IsAbs(profile) {
		return nil
	}
	local := filepath.Join(profile, "AppData", "Local")
	matches, _ := filepath.Glob(filepath.Join(local, "Packages", "OpenAI.Codex_*", "LocalCache", "Local", "Filo"))
	return append(matches, filepath.Join(local, "Filo"))
}

func fallbackDiagnosticPath() string {
	if dir := os.Getenv("TEMP"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "filo-codex-shim-diagnostic.log")
	}
	return ""
}

// appxInstallLocation resolves the installed Codex Desktop package location
// through the package manager. Tests replace it.
var appxInstallLocation = queryAppxInstallLocation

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

// Ask the package manager first. The package folder can be executable even
// when ordinary Windows accounts cannot enumerate WindowsApps.
func nativeDesktopCandidates() []string {
	var bundle []string
	if location, err := appxInstallLocation(); err == nil && location != "" {
		bundle = append(bundle, filepath.Join(location, "app", "resources", codexName))
	}
	programFiles := os.Getenv("ProgramFiles")
	if programFiles == "" {
		programFiles = `C:\Program Files`
	}
	matches, _ := filepath.Glob(filepath.Join(programFiles, "WindowsApps",
		"OpenAI.Codex_*", "app", "resources", codexName))
	sort.Strings(matches)
	return append(bundle, matches...)
}

// standaloneReleaseCandidates globs the per-user package releases.
func standaloneReleaseCandidates() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	matches, _ := filepath.Glob(filepath.Join(home, ".codex", "packages", "standalone",
		"releases", "*", "bin", codexName))
	sort.Strings(matches)
	return matches
}

func desktopFallback() (string, error) {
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
	if path, err := exec.LookPath(codexName); err == nil {
		if validated, verifyErr := validateCodexExecutable(path); verifyErr == nil {
			return validated, nil
		}
	}
	return "", errors.New("No usable native Codex executable was found")
}
