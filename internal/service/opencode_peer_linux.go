package service

import (
	"net"

	"github.com/newo-ether/filo/internal/localuser"
)

func normalTerminalPeer(pid uint32) *openCodeTerminalPeer {
	uid := localuser.UID()
	birth, ok := normalTerminalBirth(pid, uid)
	if !ok {
		return nil
	}
	return &openCodeTerminalPeer{pid: pid, sid: uid, birth: birth}
}

func normalTerminalBirth(pid uint32, uid string) (uint64, bool) {
	if uid != localuser.UID() || !localuser.Running(pid) {
		return 0, false
	}
	// The plugin's process owns the socket. Its parent shell and TTY can
	// differ across local, SSH and tmux launches.
	started, ok := linuxProcessStart(localuser.Proc(pid))
	if !ok || started.UnixNano() <= 0 {
		return 0, false
	}
	return uint64(started.UnixNano()), true
}

func (p *openCodeTerminalPeer) accept(conn net.Conn) bool {
	peer, err := localuser.Peer(conn)
	return err == nil && !p.elevated && p.matches(peer, normalTerminalBirth)
}
