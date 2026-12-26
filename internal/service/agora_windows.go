package service

import (
	"context"
	"net"

	"github.com/Microsoft/go-winio"
)

func dialAgora(ctx context.Context, name string) (net.Conn, error) {
	return winio.DialPipeContext(ctx, `\\.\pipe\`+name)
}
