package service

import (
	"context"
	"crypto/rand"
	"github.com/newo-ether/filo/internal/localuser"
	"golang.org/x/sys/unix"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestLinuxOpenCodeSharedService(t *testing.T) {
	const npm = "/home/demo/.local/lib/node_modules/@opencode/cli/bin/opencode.exe"
	server := []string{npm, "serve", "--service"}
	for _, tc := range []struct {
		path string
		args []string
		want bool
	}{
		{"/usr/bin/opencode", nil, true},
		{"/opt/opencode/opencode-cli", nil, true},
		{npm, server, true},
		{npm, nil, false},
		{npm, []string{npm, "serve"}, false},
		{npm, []string{npm, "--prompt", "serve", "--service"}, false},
		{"/tmp/opencode.exe", server, false},
		{"/tmp/other-@opencode/cli/bin/opencode.exe", server, false},
	} {
		if codeServiceImage(tc.path, tc.args) != tc.want {
			t.Errorf("unexpected service identity for %q %q", tc.path, tc.args)
		}
	}
}

func TestLinuxPeerBindsConnectionAndPresence(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	dialed, err := net.Dial("tcp4", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer dialed.Close()
	peer, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	pid := uint32(os.Getpid())
	name := filepath.Base(localuser.Image(pid))
	if !nativeTCPPeer(dialed, pid, name) || nativeTCPPeer(dialed, pid, "wrong") || nativeTCPPeer(dialed, 0, name) {
		t.Fatal("TCP peer verification")
	}
	file, err := os.CreateTemp(t.TempDir(), "lease")
	if err != nil {
		t.Fatal(err)
	}
	if !holdsPresence(file.Name(), pid) || holdsPresence(file.Name(), 0) {
		t.Fatal("open lease")
	}
	file.Close()
	if holdsPresence(file.Name(), pid) {
		t.Fatal("stale lease")
	}
	if cliTUIDirectoryKey("/home/Owner") == cliTUIDirectoryKey("/home/owner") {
		t.Fatal("Linux workspaces coalesced")
	}
}

func TestNativeJSBridgeLinux(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("requires Node.js")
	}
	root, err := os.MkdirTemp("", "filo-js")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	t.Setenv("XDG_RUNTIME_DIR", root)
	t.Setenv("XDG_DATA_HOME", root)
	pool := localPool("opencode")
	if err := os.MkdirAll(pool.dir, 0700); err != nil {
		t.Fatal(err)
	}
	secret := make([]byte, 32)
	rand.Read(secret)
	key := filepath.Join(pool.dir, "opencode.key")
	if err := os.WriteFile(key, secret, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "--input-type=module", "-e", `
 import {registerPipe,providerDirectory} from '../nativeplugins/session-pipe.mjs'
 const close=registerPipe('opencode','profile',async({op})=>({version:1,sessionId:'session',op}),providerDirectory())
 if (!close) process.exit(2)
 process.stdin.resume()
 process.stdin.on('end',close)
 `)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		in.Close()
		if cmd.Wait() != nil {
			t.Error("unclean plugin exit")
		}
	}()
	var hosts []nativeHost
	for len(hosts) == 0 && ctx.Err() == nil {
		hosts, _, _ = pool.hosts(ctx)
		if len(hosts) == 0 {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if len(hosts) != 1 || hosts[0].sessionID != "session" {
		t.Fatal("profile discovery failed")
	}
	h := hosts[0]
	var reply struct{ Op string }
	if err = h.call(ctx, "read", nil, &reply); err != nil || reply.Op != "read" {
		t.Fatal("request framing")
	}
	rand.Read(secret)
	if err = os.WriteFile(key, secret, 0600); err != nil {
		t.Fatal(err)
	}
	if h.call(ctx, "read", nil, &reply) == nil {
		t.Fatal("revoked registration accepted")
	}
}

func TestDeferredLoopbackVerifiesBeforeHeaders(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "fixture" {
			t.Error("header lost")
		}
		w.WriteHeader(204)
	}))
	raw, err := server.Listener.(*net.TCPListener).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var setErr error
	if err = raw.Control(func(fd uintptr) { setErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_DEFER_ACCEPT, 15) }); err != nil || setErr != nil {
		t.Fatalf("TCP_DEFER_ACCEPT: %v %v", err, setErr)
	}
	server.Start()
	defer server.Close()
	pid := uint32(os.Getpid())
	client := localApplicationClient(filepath.Base(localuser.Image(pid)))
	req, err := http.NewRequestWithContext((nativePeer{server.URL, pid}).context(context.Background()), "GET", server.URL+"/api/private", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "fixture")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatal(resp.StatusCode)
	}
	// Even when a dial races a process swap, no URL or header reaches it.
	a, b := net.Pipe()
	defer b.Close()
	capture := make(chan []byte, 1)
	go func() { data, _ := io.ReadAll(b); capture <- data }()
	bad := &checkedHTTPConnection{Conn: a, pid: pid}
	if _, err = bad.Write([]byte("GET /api/private HTTP/1.1\r\nAuthorization: fixture\r\n")); err == nil {
		t.Fatal("unverified request")
	}
	if data := <-capture; string(data) != "G" {
		t.Fatal("sent sensitive data")
	}
}
