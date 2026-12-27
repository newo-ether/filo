//go:build !windows

package service

import "net"

func isHarnessServicePipe(net.Conn, uint32) bool { return false }
