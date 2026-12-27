package nativescope

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestLinuxScopeRequiresBothCurrentUserAndNativeAccount(t *testing.T) {
	home := fixtureHome(t)
	ctx := context.Background()
	uid := strconv.Itoa(os.Geteuid())
	for _, invalid := range []string{"0", "0" + uid, "linux", "-1", strconv.Itoa(os.Geteuid() + 1)} {
		if _, e := Codex(ctx, fixtureKey(), invalid, home); e == nil {
			t.Fatal("unverified UID")
		}
	}
	if os.Geteuid() == 0 {
		return
	}
	id, e := Codex(ctx, fixtureKey(), uid, home)
	if e != nil || id == "" || id == scope(t, home) {
		t.Fatalf("inconsistent Linux owner: %v", e)
	}
	if e = os.Remove(filepath.Join(home, "auth.json")); e != nil {
		t.Fatal(e)
	}
	if _, e = Codex(ctx, fixtureKey(), uid, home); e == nil {
		t.Fatal("missing authentication accepted")
	}
}
