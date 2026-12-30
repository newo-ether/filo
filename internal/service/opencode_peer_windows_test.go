package service

import (
	"net"
	"testing"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func ordinaryOpenCodeFixture() bool { return !windows.GetCurrentProcessToken().IsElevated() }

func openCodeFixtureListener(t *testing.T, name string) net.Listener {
	t.Helper()
	listener, err := winio.ListenPipe(`\\.\pipe\`+name, nil)
	if err != nil {
		t.Fatal(err)
	}
	return listener
}
