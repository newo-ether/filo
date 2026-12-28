//go:build !windows

package codexshim

import "os/exec"

func watchDesktop() (<-chan struct{}, func()) { return nil, func() {} }

func startOwned(cmd *exec.Cmd) (*nativeChild, error) { return startPlain(cmd) }
