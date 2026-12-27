//go:build !windows && !linux

package service

import (
	"context"
	"net"
)

func dialNativePipe(context.Context, string) (net.Conn, error) { return nil, sourceUnsupported() }

func nativeProcessRunning(uint32) bool { return false }
