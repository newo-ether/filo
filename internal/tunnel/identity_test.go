package tunnel

import (
	"context"
	"encoding/json"
	tc "github.com/tailscale/tailcat"
	"os"
	"path/filepath"
	"tailscale.com/types/key"
	"testing"
)

func TestIdentity(t *testing.T) {
	dir := t.TempDir()
	id := identity{Node: key.NewNode(), PSK: tc.NewPresharedKey(), Region: 1}
	data, _ := json.Marshal(withAddress(id))
	if err := os.WriteFile(filepath.Join(dir, "tailcat.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	addr, err := Address(dir)
	if err != nil || addr != id.address() {
		t.Fatal("restart")
	}
	ci, err := tc.ParseAddr(tc.Addr(addr))
	if err != nil || !ci.PresharedKey.Equal(id.PSK) || ci.RegionID != 1 || ci.ServerPublic.NodePublic != id.Node.Public() {
		t.Fatal("wrong identity")
	}
	if _, _, _, err = Listen(context.Background(), []byte("{}"), 7435); err == nil {
		t.Fatal("broken identity replaced")
	}
}
