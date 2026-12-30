package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/newo-ether/filo/internal/localuser"
	"github.com/newo-ether/filo/internal/protocol"
	"golang.org/x/sys/unix"
)

func TestGravityKernelPresenceRequiresAnExclusiveOwner(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "lock")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(int(f.Fd()), &st) != nil {
		t.Fatal("stat")
	}
	pid := uint32(os.Getpid())
	test := func(want bool) {
		t.Helper()
		data, e := os.ReadFile(filepath.Join(localuser.Proc(pid), "fdinfo", strconv.Itoa(int(f.Fd()))))
		if e != nil || ownsGravityLock(data, pid, &st) != want || ownsGravityLock(data, pid+1, &st) {
			t.Fatal("wrong PID or lock state", e)
		}
		other := st
		other.Ino++
		if ownsGravityLock(data, pid, &other) {
			t.Fatal("wrong inode")
		}
	}
	test(false)
	for _, flag := range []int{unix.LOCK_SH, unix.LOCK_EX, unix.LOCK_UN} {
		if err = unix.Flock(int(f.Fd()), flag); err != nil {
			t.Fatal(err)
		}
		test(flag == unix.LOCK_EX)
	}
}

func TestGravityPrivateTranscriptRejectsEscapeAndUnboundFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "session")
	if os.WriteFile(target, []byte("secret"), 0600) != nil || os.Symlink(filepath.Dir(target), filepath.Join(root, "brain")) != nil {
		t.Fatal("fixture")
	}
	if os.Link(target, filepath.Join(root, "alias")) != nil {
		t.Fatal("hard link")
	}
	for _, path := range []string{target, "../session", "brain/session", "alias"} {
		if f, e := localuser.OpenPrivateIn(root, path); e == nil {
			f.Close()
			t.Fatal("unsafe transcript path")
		}
	}
	p := gravityProvider{dir: root, kind: "cli"}
	if _, err := p.directory(context.Background()); err == nil {
		t.Fatal("admitted saved files without terminal")
	}
}

func TestGravityTerminalProjectionOmitsInternalContext(t *testing.T) {
	one, two, three, four, five := 1, 2, 3, 4, 5
	var records = []gravityLogRecord{
		{Index: &one, Type: "USER_INPUT", Source: "USER_EXPLICIT", Status: "DONE", Content: "<USER_REQUEST>\ncheck\n</USER_REQUEST>\n<ADDITIONAL_METADATA>secret"},
		{Index: &two, Type: "PLANNER_RESPONSE", Source: "MODEL", Status: "DONE", Model: "neon-high"},
		{Index: &three, Type: "GENERIC", Source: "MODEL", Status: "DONE", Content: "output"},
		{Index: &four, Type: "GENERIC", Source: "MODEL", Status: "DONE", Content: "secret"},
		{Index: &five, Type: "PLANNER_RESPONSE", Source: "MODEL", Status: "DONE", Model: "neon-high", Content: "done"},
	}
	if err := json.Unmarshal([]byte(`{"tool_calls":[{"name":"read_file","args":{"Path":"\"file\""}}],"input_tokens":20,"output_tokens":2}`), &records[1]); err != nil {
		t.Fatal(err)
	}
	var page protocol.ConversationPage
	m := projectTerminal(&page, "fixture", records)
	b, err := json.Marshal(page)
	if err != nil || m != "neon-high" || strings.Contains(string(b), "secret") || len(page.Messages) != 3 {
		t.Fatal("projection", err)
	}
	if n := terminalOccupancy(records[:3]); n == nil || *n != 22 || terminalOccupancy(records) != nil {
		t.Fatal("native token count unavailable or stale")
	}
	tool := page.Messages[1]
	if tool.Activity.State != "succeeded" || tool.Activity.Result.Value != "output" || tool.TokenUsage.TotalTokenCount != 22 ||
		tool.TurnID != page.Messages[0].TurnID || page.Messages[2].TurnID != tool.TurnID {
		t.Fatal("tool")
	}
	obs := gravityRow{id: "fixture", observer: gravityTerminal{key: "a"}}
	a := obs.observationGrant("scope")
	obs.observer = gravityTerminal{key: "b"}
	bind := obs.observationGrant("scope")
	if a.Binding == bind.Binding || !a.Capabilities.History || a.Capabilities.IdleSend || a.Capabilities.Stop || a.Capabilities.Uploads || a.Capabilities.Models || a.Capabilities.Controls.Answer {
		t.Fatal("terminal access")
	}
}

func TestGravityTranscriptIncludesSeparateCacheReads(t *testing.T) {
	var row gravityLogRecord
	if err := json.Unmarshal([]byte(`{"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","input_tokens":198,"cache_read_tokens":16000,"output_tokens":7}`), &row); err != nil {
		t.Fatal(err)
	}
	if n := terminalOccupancy([]gravityLogRecord{row}); n == nil || *n != 16205 {
		t.Fatal("lost a cache-dominated sample")
	}
	got := row.usage()
	if got == nil || got.InputTokenCount == nil || *got.InputTokenCount != 16198 || got.CachedInputTokenCount == nil || *got.CachedInputTokenCount != 16000 {
		t.Fatal("incorrect standalone message input")
	}
}

func TestGravityTranscriptCursorSurvivesAnAppend(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for i := 0; i < 67; i++ {
		fmt.Fprintf(f, `{"step_index":%d,"created_at":"2026-01-01T01:00:00Z","type":"PLANNER_RESPONSE"}`+"\n", i)
	}
	f.WriteString(`{"step_index":67`)
	next, rows, err := transcriptWindow(f, "owner", "")
	if err != nil || len(rows) != 48 || *rows[0].Index != 19 {
		t.Fatal("latest", err)
	}
	f.WriteString(`,"created_at":"2026-01-01T01:00:00Z"}` + "\n")
	cursor := "owner/" + strconv.FormatInt(next, 10)
	if _, _, err := transcriptWindow(f, "other", cursor); err == nil {
		t.Fatal("foreign cursor")
	}
	n, rows, err := transcriptWindow(f, "owner", cursor)
	if err != nil || n != 0 || len(rows) != 19 || *rows[18].Index != 18 {
		t.Fatal("earlier", err)
	}
}

func TestGravityMissingTranscriptStillRequiresTheLiveLockAndRejectsUnsafePaths(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	terminal := gravityTerminal{root: root, id: "12000000-0000-4000-8000-000000000001", key: "expired"}
	if f, err := terminal.open(); err != nil || f != nil {
		t.Fatal("missing transcript treated as an invalid path", err)
	}
	if _, ok := terminal.row("orphan"); ok {
		t.Fatal("absent transcript admitted an unlocked session")
	}
	for _, cursor := range []string{"", "expired/1"} {
		if _, err := terminal.page(context.Background(), gravityRow{id: terminal.id}, cursor); err == nil {
			t.Fatal("unverified owner received an empty page or history")
		}
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "brain")); err != nil {
		t.Fatal(err)
	}
	if f, err := terminal.open(); err == nil || f != nil {
		t.Fatal("unsafe transcript path treated as a missing log")
	}
}
