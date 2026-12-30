package service

import (
	"net"
	"os"
	"testing"

	"github.com/newo-ether/filo/internal/localuser"
)

func ordinaryOpenCodeFixture() bool { return true }

func openCodeFixtureListener(t *testing.T, name string) net.Listener {
	t.Helper()
	root, err := os.MkdirTemp("/tmp", "filo-peer-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	t.Setenv("XDG_RUNTIME_DIR", root)
	path, err := localuser.Endpoint(name)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	return listener
}
