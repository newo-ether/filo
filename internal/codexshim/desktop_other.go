//go:build !linux

package codexshim

func nativeDesktopCandidates() []string { return nil }
