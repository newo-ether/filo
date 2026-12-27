package service

import (
	"context"
	"github.com/newo-ether/filo/internal/localuser"
	"net"
)

func dialNativePipe(ctx context.Context, name string) (net.Conn, error) {
	path, err := localuser.Endpoint(name)
	if err != nil {
		return nil, err
	}
	conn, err := new(net.Dialer).DialContext(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	if _, err = localuser.Peer(conn); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}
func nativeProcessRunning(pid uint32) bool { return localuser.Running(pid) }
