//go:build !linux

package service

import (
	"net"
	"net/http"
)

const (
	gravityTerminalImage = "agy.exe"
	gravityHubImage      = "language_server.exe"
	codeDesktopImage     = "opencode-desktop.exe"
)

func codeServiceClient() *http.Client {
	return localApplicationClient("opencode.exe", "opencode-cli.exe")
}

func validatedApplicationConnection(c net.Conn, pid uint32, images ...string) (net.Conn, error) {
	if !nativeTCPPeer(c, pid, images...) {
		c.Close()
		return nil, sourceAccessChanged()
	}
	return c, nil
}
