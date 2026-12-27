//go:build !windows

package service

import "net"

func normalTerminalProcess(uint32) bool                   { return true }
func systemTerminalGateway() bool                         { return false }
func terminalProcessIDs() (map[uint32]bool, error)        { return nil, sourceUnsupported() }
func elevatedTerminalBirth(uint32, string) (uint64, bool) { return 0, false }
func (*elevatedTerminalPeer) accept(net.Conn) bool        { return false }
