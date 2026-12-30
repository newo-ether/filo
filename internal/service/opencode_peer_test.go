//go:build windows || linux

package service

import (
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOpenCodeOrdinaryRegistrationPinsConnectedOwner(t *testing.T) {
	pool := bridgePool{dir: t.TempDir(), source: "opencode"}
	id := fmt.Sprintf("opencode-%d-%x.host", os.Getpid(), make([]byte, 12))
	// The deployed TUI sends only a store hash. Its process ID is in the file name.
	if err := os.WriteFile(filepath.Join(pool.dir, id), []byte(`{"storeId":"`+strings.Repeat("a", 64)+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	var hash [32]byte
	if _, err := rand.Read(hash[:]); err != nil {
		t.Fatal(err)
	}
	h, ok := pool.readHost(id, nil, fmt.Sprintf("%x", hash))
	if !ordinaryOpenCodeFixture() {
		if ok {
			t.Fatal("admitted an elevated server as an ordinary terminal")
		}
		t.Skip("ordinary peer needs a non-elevated test process")
	}
	if !ok || h.terminalPeer == nil || h.terminalPeer.birth == 0 || h.terminalPeer.pid != uint32(os.Getpid()) {
		t.Fatal("live legacy registration has no process binding")
	}
	listener := openCodeFixtureListener(t, h.pipe)
	defer listener.Close()
	original := *h.terminalPeer
	for _, change := range []string{"valid", "pid", "birth", "account"} {
		t.Run(change, func(t *testing.T) {
			peer := original
			switch change {
			case "pid":
				peer.pid++
			case "birth":
				peer.birth++
			case "account":
				peer.sid += "x"
			}
			if change != "valid" && peer.identity() == original.identity() {
				t.Fatal("prior native scope survived a change of owner")
			}
			host := h
			host.terminalPeer = &peer
			accepted := make(chan net.Conn, 1)
			go func() { server, _ := listener.Accept(); accepted <- server }()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			client, err := host.dial(ctx, h.pipe)
			if client != nil {
				defer client.Close()
			}
			select {
			case server := <-accepted:
				if server == nil {
					t.Fatal("no synthetic endpoint")
				}
				defer server.Close()
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if change == "valid" {
				if err != nil || client == nil {
					t.Fatalf("valid client lost: %v", err)
				}
			} else if err == nil || client != nil {
				t.Fatal("stale owner reached handshake")
			}
		})
	}
}
