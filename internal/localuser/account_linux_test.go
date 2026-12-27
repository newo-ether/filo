package localuser

import (
	"golang.org/x/sys/unix"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestFileProtection(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "key")
	if err := os.WriteFile(file, make([]byte, 32), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := OpenPrivate(file)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	check := func(p string) {
		t.Helper()
		if f, e := OpenPrivate(p); e == nil {
			f.Close()
			t.Fatal("unsafe credential accepted")
		}
	}
	link := file + ".link"
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	check(link)
	if err := os.Chmod(file, 0640); err != nil {
		t.Fatal(err)
	}
	check(file)
	if err := os.Chmod(file, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(file, file+".other"); err != nil {
		t.Fatal(err)
	}
	check(file)
	check(file + ".other")
	if err := unix.Mkfifo(file+".fifo", 0600); err != nil {
		t.Fatal(err)
	}
	check(file + ".fifo")
	check(dir)
	check("relative")
}
func TestPrivateRuntimeAndPeer(t *testing.T) {
	dir, err := os.MkdirTemp("", "filo-sock")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	path, err := Endpoint("会话")
	if err != nil || len(path) > 107 || filepath.Dir(path) != filepath.Join(dir, "filo") || !PrivateDir(filepath.Dir(path)) {
		t.Fatal("socket path")
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if pid, err := Peer(client); err != nil || int(pid) != os.Getpid() {
		t.Fatal("process owner")
	}
	if err := os.Chmod(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := Endpoint("another"); err == nil {
		t.Fatal("shared socket parent accepted")
	}
}
