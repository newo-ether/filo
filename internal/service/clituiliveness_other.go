//go:build !windows && !linux

package service

import "errors"

// enumerateCLITUIProcesses has no direct observation outside Windows; the
// wrapper records remain the only liveness source.
func enumerateCLITUIProcesses() []cliTUIProcess { return nil }

// cliTUIRecordChildAlive trusts the heartbeat outside Windows.
func cliTUIRecordChildAlive(int) bool { return true }

// cliTUIProfileLocalAppData has no token-based profile source outside Windows.
func cliTUIProfileLocalAppData() (string, error) {
	return "", errors.New("profile lookup is unavailable")
}
