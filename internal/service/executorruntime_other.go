//go:build !linux

package service

import "time"

const (
	// executorDesktopRuntimeScript resolves the installed desktop runtime, and
	// executorDesktopRuntimeTimeout bounds that PowerShell call.
	executorDesktopRuntimeScript  = "resolve-desktop-runtime.ps1"
	executorDesktopRuntimeTimeout = 60 * time.Second
)

// resolveDesktopRuntime asks the Windows-provided shell for the installed
// desktop runtime of the current user.
func resolveDesktopRuntime() (string, error) {
	script, err := deploymentPath("scripts", executorDesktopRuntimeScript)
	if err != nil {
		return "", err
	}
	stdout, err := windowsPowerShell(script, nil, executorDesktopRuntimeTimeout)
	if err != nil {
		return "", err
	}
	return parseDesktopRuntime(stdout)
}
