//go:build !windows && !linux

package service

import "net"

func normalTerminalPeer(uint32) *openCodeTerminalPeer { return nil }
func (*openCodeTerminalPeer) accept(net.Conn) bool    { return false }
