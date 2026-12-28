package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

const terminalProofLimit = 128

var terminalImages = map[string]string{"antigravity-cli": gravityTerminalImage, codexCLISource: "codex.exe"}

// Use only selected sources in the protected gateway configuration. The
// client cannot request another executable, PID or account.
func selectedTerminalImages(ids []string) map[string]string {
	selected := make(map[string]string)
	for _, id := range ids {
		if image, ok := terminalImages[id]; ok {
			selected[image] = id
		}
	}
	return selected
}

func terminalProofPipe(sid string) string {
	return `\\.\pipe\filo-terminal-presence-v1-` + sid
}

// Keep discovery hints local to one listener and one selected account. A
// catalog or control may open several authenticated connections in a row.
// Re-enumerating the entire process table on each dial can outlast a short
// turn. Every hint still needs fresh kernel evidence before it is published.
type terminalRoster struct {
	candidates []terminalProof
	nextScan   time.Time
}

// The pipe accept loop is the sole caller.
func (r *terminalRoster) current(now time.Time, sid string, selected map[string]string) []terminalProof {
	if !now.Before(r.nextScan) {
		r.candidates = terminalSnapshot(sid, selected)
		r.nextScan = now.Add(750 * time.Millisecond)
		return r.candidates
	}
	live := r.candidates[:0]
	for _, p := range r.candidates {
		for image, source := range selected {
			if source == p.Source && p.Started != 0 && ownedTerminalBirth(p.PID, sid, image) == p.Started {
				live = append(live, p)
				break
			}
		}
	}
	r.candidates = live
	return live
}

// The OS rejects remote pipe clients. A read-only connection receives
// one bounded snapshot. There is no command, request payload or file input.
func startTerminalProofs(ids []string, sid string) (func(), error) {
	selected := selectedTerminalImages(ids)
	if len(selected) == 0 {
		return func() {}, nil
	}
	if !systemServiceSIDPattern.MatchString(sid) || !systemTerminalGateway() {
		return nil, errors.New("Terminal ownership requires the system gateway")
	}
	listener, err := winio.ListenPipe(terminalProofPipe(sid), &winio.PipeConfig{
		SecurityDescriptor: "O:SYG:SYD:P(D;;GA;;;NU)(A;;GA;;;SY)(A;;GR;;;" + sid + ")",
		OutputBufferSize:   16384,
	})
	if err != nil {
		return nil, errors.New("Could not publish local terminal ownership")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		var roster terminalRoster
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
			_ = json.NewEncoder(conn).Encode(roster.current(time.Now(), sid, selected))
			conn.Close()
		}
	}()
	return func() { listener.Close(); <-done }, nil
}

func systemOwnedPipe(c net.Conn) bool {
	f, ok := c.(interface{ Fd() uintptr })
	if !ok {
		return false
	}
	sd, err := windows.GetSecurityInfo(windows.Handle(f.Fd()), windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	owner, _, err := sd.Owner()
	return err == nil && owner != nil && owner.IsWellKnown(windows.WinLocalSystemSid)
}

// Never trust a port, filename, heartbeat, or a pipe squatted by another user.
// Keep the ordinary desktop connection and credentials at their normal integrity.
func terminalProofs(ctx context.Context, source string) map[uint32]uint64 {
	if terminalImages[source] == "" || ctx.Err() != nil {
		return nil
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil
	}
	sid := user.User.Sid.String()
	if !systemServiceSIDPattern.MatchString(sid) {
		return nil
	}
	bounded, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	c, err := winio.DialPipeAccess(bounded, terminalProofPipe(sid), windows.GENERIC_READ)
	if err != nil {
		return nil
	}
	defer c.Close()
	if !systemOwnedPipe(c) {
		return nil
	}
	deadline, _ := bounded.Deadline()
	c.SetReadDeadline(deadline)
	body, err := io.ReadAll(io.LimitReader(c, 16385))
	if err != nil || len(body) > 16384 || bounded.Err() != nil {
		return nil
	}
	return decodeTerminalProofs(body, source)
}

func cliWriterOwners(ctx context.Context) map[uint32]uint64 {
	return terminalProofs(ctx, codexCLISource)
}

// A fresh process stamp and a kernel-owned connected flow are both required
// before any bearer material or input is sent to the native CLI. The service
// never opens the user's registration file or sends the command.
func verifiedGravityClient(expected uint32, started uint64) *http.Client {
	return pinnedApplicationClient(func(ctx context.Context, c net.Conn, pid uint32) (net.Conn, error) {
		if started == 0 || pid != expected || !loopbackFlowOwned(c, pid) || terminalProofs(ctx, "antigravity-cli")[pid] != started {
			c.Close()
			return nil, sourceAccessChanged()
		}
		return c, nil
	})
}

func decodeTerminalProofs(body []byte, source string) map[uint32]uint64 {
	var rows []terminalProof
	if json.Unmarshal(body, &rows) != nil || len(rows) > terminalProofLimit {
		return nil
	}
	result := make(map[uint32]uint64)
	seen := make(map[uint32]bool)
	for _, row := range rows {
		if row.PID <= 4 || row.Started == 0 || seen[row.PID] || terminalImages[row.Source] == "" {
			return nil
		}
		seen[row.PID] = true
		if row.Source == source {
			result[row.PID] = row.Started
		}
	}
	return result
}
