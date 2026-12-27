//go:build !linux && !windows

package codexshim

func nativeDesktopCandidates() []string { return nil }
