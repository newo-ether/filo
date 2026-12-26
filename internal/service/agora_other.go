//go:build !windows

package service

import (
	"context"
	"net"
)

func dialAgora(context.Context, string) (net.Conn, error) { return nil, sourceUnsupported() }
