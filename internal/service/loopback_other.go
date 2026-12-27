//go:build !windows && !linux

package service

import "net"

func nativeTCPPeer(net.Conn, uint32, ...string) bool { return false }

func nativeAppRunning(string) bool { return false }
