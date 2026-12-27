package linuxinstall

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestHarnessPatchRoundTrip(t *testing.T) {
	root := "/home/a b/owner's #1/Filo/providers"
	for _, sample := range []string{"", "[]", "[] # profile\r\n", "\ufeff---\n# settings\n- remove:\n  - id: foo\n", "# last comment", "\r\n # enabled\r\n- insert: []\r\n", " # head\n[]\n# tail\n", "  []  \n"} {
		raw := []byte(sample)
		a, e := patchHarness(raw, root, "", "abcd", false)
		if e != nil {
			t.Errorf("insert %q: %v", sample, e)
			continue
		}
		b, e := patchHarness(a, root, "abcd", "ef01", false)
		if e != nil || bytes.Count(b, []byte("# Begin Filo")) != 1 || bytes.Contains(b, []byte("filo-abcd")) || !bytes.Contains(b, []byte("a%20b/owner")) {
			t.Errorf("upgrade %q: %v", sample, e)
			continue
		}
		c, e := patchHarness(b, root, "ef01", "", false)
		if e != nil || c == nil || !bytes.Equal(c, raw) {
			t.Errorf("restore %q got %q: %v", sample, c, e)
		}
	}
	fresh, e := patchHarness(nil, root, "", "test", false)
	if e != nil || fresh == nil {
		t.Fatal(e)
	}
	if removed, e := patchHarness(fresh, root, "test", "", true); e != nil || removed != nil {
		t.Fatal("remove only generated file")
	}
	for _, bad := range []string{"a: b\n", "# Begin Filo native sessions\n", string(fresh) + "# End Filo native sessions\n", strings.Replace(string(fresh), "name:", "custom:", 1), "\xff"} {
		if _, err := patchHarness([]byte(bad), root, "test", "new", false); err == nil {
			t.Errorf("would edit unknown patch %q", bad)
		}
	}
}

func testLayout(t *testing.T) layout {
	t.Helper()
	h := t.TempDir()
	if err := os.Chmod(h, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", h)
	for _, k := range []string{"XDG_DATA_HOME", "XDG_CONFIG_HOME", "DSH_HOME", "OPENCODE_CONFIG_DIR", "CLAUDE_CONFIG_DIR"} {
		t.Setenv(k, "")
	}
	if os.Getuid() == 0 {
		if _, e := paths(); e == nil {
			t.Fatal("setup must not target root")
		}
		t.Skip("per-user operation")
	}
	p, e := paths()
	if e != nil || !strings.HasPrefix(p.root, h+"/") || !strings.HasPrefix(p.config, h+"/") {
		t.Fatal("test profile was not isolated", e)
	}
	return p
}

func TestSelectionAndNavigation(t *testing.T) {
	p := testLayout(t)
	for _, ids := range [][]string{nil, {"unknown"}, {"opencode", "opencode"}, {"deepseek-desktop"}} {
		if _, err := canonical(ids); err == nil {
			t.Error("accepted selection", ids)
		}
	}
	ids, e := canonical([]string{"deepseek-harness", "agora-desktop"})
	if e != nil || !slices.Equal(nativeSources(ids), []string{"agora-desktop", "deepseek-desktop"}) || ids[1] != "deepseek-harness" {
		t.Fatal("product mapping")
	}
	var log bytes.Buffer
	u := ui{&log, true}
	u.banner()
	for i := 1; i <= 4; i++ {
		u.step(i, "Checked")
	}
	if !strings.Contains(log.String(), "◆ Filo") || !strings.Contains(log.String(), "[4/4]") {
		t.Error("shared identity or progress missing")
	}
	t.Setenv("HOME", p.home+"/a%u \"b")
	t.Setenv("CLAUDE_CONFIG_DIR", p.home+"/claude")
	unit := string(p.unit(false))
	if !strings.Contains(unit, "WorkingDirectory=%h\n") || !strings.Contains(unit, "a%%u \\\"b") || !strings.Contains(unit, "ExecStart=:\"") || strings.Contains(unit, "token") {
		t.Error("unit must escape specifiers and omit secrets")
	}
}

func TestPrivateLayoutAndManagedFiles(t *testing.T) {
	p := testLayout(t)
	f, e := p.lock()
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if other, err := p.lock(); err == nil {
		other.Close()
		t.Fatal("concurrent setup")
	}
	if err := os.Symlink(p.state, filepath.Join(p.home, "trap")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/outside", filepath.Join(p.home, "trap", "child"), filepath.Join(p.home, "..", "escape")} {
		if p.check(path, true) == nil {
			t.Errorf("unsafe path %s", path)
		}
	}
	file := filepath.Join(p.root, "other")
	if e = os.WriteFile(file, []byte("owned"), 0600); e != nil {
		t.Fatal(e)
	}
	c := changes{paths: p, owned: map[string]string{}, managed: map[string]string{}}
	if c.manage("other", file, nil, 0) != nil || len(c.files) != 0 {
		t.Fatal("must not remove unowned")
	}
	if c.manage("other", file, []byte("replace"), 0600) == nil {
		t.Fatal("unrecognized file")
	}
	c.owned["other"] = digest([]byte("owned"))
	if e = c.manage("other", file, []byte("replace"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(file, []byte("concurrent edit"), 0600); e != nil {
		t.Fatal(e)
	}
	if c.apply(c.files[0]) == nil {
		t.Fatal("concurrent edit overwritten")
	}
	if e = os.Link(file, file+"2"); e != nil {
		t.Fatal(e)
	}
	if _, e = readFile(file, 100); e == nil {
		t.Fatal("unexpected linked component")
	}
}

func TestProviderCredentialOwnership(t *testing.T) {
	p := testLayout(t)
	c := changes{paths: p, owned: map[string]string{}, managed: map[string]string{}}
	key := filepath.Join(p.home, "existing.key")
	if err := os.WriteFile(key, bytes.Repeat([]byte{42}, 32), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.providerKey("existing", key, true); err != nil || len(c.managed) != 0 || len(c.files) != 0 {
		t.Fatal("pre-provisioned provider key adopted")
	}
	if err := c.providerKey("existing", key, false); err != nil || len(c.files) != 0 {
		t.Fatal("pre-provisioned provider key removed")
	}
	if err := c.providerKey("managed", key+"2", true); err != nil || len(c.files) != 1 || len(c.files[0].after.data) != 32 || c.files[0].after.mode != 0600 {
		t.Fatal("missing private generated key")
	}
}
