package codexshim

import (
	"path/filepath"
	"testing"
)

func TestSimultaneousDesktopPublication(t *testing.T) {
	path := filepath.Join(t.TempDir(), RuntimeFileName)
	release, err := claimPublication(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := claimPublication(path)
	release()
	if err == nil {
		second()
		t.Fatal("second publisher admitted")
	}
	next, err := claimPublication(path)
	if err != nil {
		t.Fatal(err)
	}
	next()
}
