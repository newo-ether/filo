//go:build !windows

package service

func systemTerminalGateway() bool                         { return false }
func terminalProcessIDs() (map[uint32]bool, error)        { return nil, sourceUnsupported() }
func elevatedTerminalBirth(uint32, string) (uint64, bool) { return 0, false }
