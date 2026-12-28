package service

import (
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTerminalProofsCheckOwnerAndProcessStart(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	image := strings.ToLower(filepath.Base(path))
	allowed := map[string]string{image: codexCLISource}
	pid := uint32(os.Getpid())
	birth := processBirth(pid)
	if birth == 0 || ownedTerminalBirth(pid, "S-1-0-0", image) != 0 || ownedTerminalBirth(pid, user.User.Sid.String(), "unknown.exe") != 0 {
		t.Fatal("owner or image mismatch")
	}
	rows := terminalSnapshot(user.User.Sid.String(), allowed)
	proofs := map[uint32]uint64{}
	for _, row := range rows {
		proofs[row.PID] = row.Started
	}
	rec := cliTUIProcess{PID: os.Getpid(), Created: cliKernelBirth(birth), Remote: true}
	if !terminalRecordMatches(rec, proofs) || terminalRecordMatches(rec, nil) {
		t.Fatal("missing live kernel match")
	}
	rec.Created = rec.Created.Add(time.Microsecond)
	if terminalRecordMatches(rec, proofs) {
		t.Fatal("stale PID")
	}
	rec.Created = cliKernelBirth(birth)
	rec.Remote = false
	if terminalRecordMatches(rec, proofs) {
		t.Fatal("unmanaged record got control")
	}
}
func TestTerminalProofDecoderRejectsMixedOrAmbiguousOwners(t *testing.T) {
	selected := selectedTerminalImages([]string{"opencode", "antigravity-cli", "codex"})
	if len(selected) != 1 || selected[gravityTerminalImage] != "antigravity-cli" {
		t.Fatal(selected)
	}
	const row = `{"PID":52,"Started":678,"Source":"codex-cli"}`
	if p := decodeTerminalProofs([]byte("["+row+"]"), codexCLISource); p[52] != 678 {
		t.Fatal("missing record")
	}
	if p := decodeTerminalProofs([]byte("["+row+"]"), "antigravity-cli"); len(p) != 0 {
		t.Fatal("cross source leak")
	}
	for _, raw := range []string{row + "," + row, strings.Replace(row, "52", "1", 1), strings.Replace(row, "678", "0", 1), strings.Replace(row, "codex-cli", "other", 1), "{", strings.Repeat(row+",", terminalProofLimit) + row} {
		if decodeTerminalProofs([]byte("["+raw+"]"), codexCLISource) != nil {
			t.Fatal("malformed proof")
		}
	}
}
