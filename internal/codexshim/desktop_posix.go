//go:build !windows

package codexshim

import (
	"errors"
	"os"
	"path/filepath"
)

const codexName = "codex"

func sameName(a, b string) bool            { return a == b }
func executableMode(mode os.FileMode) bool { return mode.IsRegular() && mode&0111 != 0 }

// The app launcher and the systemd user worker can inherit different Windows
// variables. Only the native cache root is a rendezvous for this user.
func runtimeBase() string {
	if base := os.Getenv("XDG_CACHE_HOME"); filepath.IsAbs(base) {
		return base
	}
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		return filepath.Join(home, ".cache")
	}
	return ""
}

func additionalRuntimeDirs() []string { return nil }
func fallbackDiagnosticPath() string  { return "" }

// A missing Desktop bundle must not start an independent terminal runtime.
func desktopFallback() (string, error) { return "", errors.New("Desktop runtime is unavailable") }
