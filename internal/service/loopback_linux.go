package service

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/newo-ether/filo/internal/localuser"
)

const (
	gravityTerminalImage = "agy"
	gravityHubImage      = "language_server"
	codeDesktopImage     = "opencode"
)

// The first OpenCode client starts the service shared by the GUI and TUI.
// The npm package ships a Linux ELF named opencode.exe. Only accept it in
// its service role. The desktop window and accepted socket are separate checks.
func codeServiceClient() *http.Client {
	return pinnedApplicationClient(func(_ context.Context, c net.Conn, pid uint32) (net.Conn, error) {
		path := localuser.Image(pid)
		if !codeServiceImage(path, localuser.Args(pid)) {
			c.Close()
			return nil, sourceAccessChanged()
		}
		return validatedApplicationConnection(c, pid, filepath.Base(path))
	})
}

func codeServiceImage(path string, args []string) bool {
	switch filepath.Base(path) {
	case "opencode", "opencode-cli":
		return true
	case "opencode.exe":
		return strings.HasSuffix(path, "/@opencode/cli/bin/opencode.exe") &&
			len(args) >= 3 && args[1] == "serve" && slices.Contains(args[2:], "--service")
	}
	return false
}

var desktopProcessHint atomic.Uint32

func nativeAppRunning(name string) bool {
	// The bundled Linux GUI and CLI need not have the same package layout.
	// The background --service alone never counts as the owner's window.
	owns := func(pid uint32, path string) bool {
		if filepath.Base(path) != name {
			return false
		}
		args := localuser.Args(pid)
		if len(args) == 0 || slices.Contains(args, "--service") {
			return false
		}
		if name == codeDesktopImage && (slices.Contains(args, "serve") || slices.Contains(args, "web") ||
			strings.Contains(path, "/opencode-ai/") || strings.Contains(path, "/@opencode/cli/")) {
			return false
		}
		desktopProcessHint.Store(pid)
		return true
	}
	if pid := desktopProcessHint.Load(); pid != 0 && owns(pid, localuser.Image(pid)) {
		return true
	}
	return localuser.Visit(name, owns)
}

// The listener alone is insufficient: a port can be rebound between lookup
// and dial. Before transmitting credentials, match the exact accepted TCP
// pair to a descriptor of the expected process under the current account.
func nativeTCPPeer(conn net.Conn, pid uint32, images ...string) bool {
	self, ok := conn.LocalAddr().(*net.TCPAddr)
	peer, remote := conn.RemoteAddr().(*net.TCPAddr)
	if !ok || !remote || !self.IP.IsLoopback() || !peer.IP.IsLoopback() || self.IP.To4() == nil || peer.IP.To4() == nil {
		return false
	}
	path := localuser.Image(pid)
	if path == "" || !slices.Contains(images, filepath.Base(path)) {
		return false
	}
	for n := 0; n < 7; n++ {
		if n > 0 {
			time.Sleep(time.Duration(1<<n) * time.Millisecond)
		}
		for _, family := range []string{"tcp", "tcp6"} {
			inode := acceptedInode(pid, family, peer, self)
			if inode == "" {
				continue
			}
			if localuser.OwnsFD(pid, func(fd string) bool {
				target, err := os.Readlink(fd)
				return err == nil && target == "socket:["+inode+"]"
			}) {
				return localuser.Image(pid) == path
			}
		}
	}
	return false
}

func acceptedInode(pid uint32, family string, local, remote *net.TCPAddr) string {
	addr := func(x *net.TCPAddr) string {
		// procfs prints each word of the address in host byte order.
		ip := x.IP.To4()
		if family == "tcp6" {
			ip = x.IP.To16()
		}
		var b strings.Builder
		for len(ip) >= 4 {
			fmt.Fprintf(&b, "%08X", binary.NativeEndian.Uint32(ip))
			ip = ip[4:]
		}
		fmt.Fprintf(&b, ":%04X", x.Port)
		return b.String()
	}
	localAddr, remoteAddr := addr(local), addr(remote)
	f, err := os.Open(filepath.Join(localuser.Proc(pid), "net", family))
	if err != nil {
		return ""
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		parts := strings.Fields(lines.Text())
		if len(parts) < 10 || parts[1] != localAddr || parts[2] != remoteAddr || parts[3] != "01" || parts[7] != localuser.UID() {
			continue
		}
		if i, err := strconv.ParseUint(parts[9], 10, 64); err == nil && i > 0 {
			return parts[9]
		}
	}
	return ""
}

func holdsPresence(path string, pid uint32) bool {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || !localuser.Running(pid) {
		return false
	}
	return localuser.OwnsFD(pid, func(fd string) bool {
		info, err := os.Stat(fd)
		return err == nil && os.SameFile(info, st)
	})
}

// A Linux server using TCP_DEFER_ACCEPT does not have an accepted descriptor
// until it receives a byte. Release only a public HTTP verb first. The URL,
// headers, credentials and body stay local until the connected fd is proven.
type checkedHTTPConnection struct {
	net.Conn
	pid     uint32
	images  []string
	mu      sync.Mutex
	checked bool
}

func validatedApplicationConnection(c net.Conn, pid uint32, images ...string) (net.Conn, error) {
	if !slices.Contains(images, filepath.Base(localuser.Image(pid))) {
		c.Close()
		return nil, sourceAccessChanged()
	}
	return &checkedHTTPConnection{Conn: c, pid: pid, images: images}, nil
}
func (c *checkedHTTPConnection) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.checked || len(p) == 0 {
		return c.Conn.Write(p)
	}
	method, _, _ := strings.Cut(string(p[:min(len(p), 8)]), " ")
	if !slices.Contains([]string{"GET", "POST", "PUT", "DELETE", "PATCH", "HEAD"}, method) {
		c.Close()
		return 0, sourceAccessChanged()
	}
	n, err := c.Conn.Write(p[:1])
	if err != nil || n != 1 || !nativeTCPPeer(c.Conn, c.pid, c.images...) {
		c.Close()
		return n, sourceAccessChanged()
	}
	c.checked = true
	more, err := c.Conn.Write(p[1:])
	return n + more, err
}

// PrivateWorkerPeer checks an accepted loopback connection before the
// installer transmits a private worker health credential.
func PrivateWorkerPeer(c net.Conn, pid uint32) bool { return nativeTCPPeer(c, pid, "filo") }
