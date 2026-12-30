package service

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// An immutable observation of this daemon and this native home. Only loaded,
// eligible main threads reach this boundary. Never enumerate a saved library to
// find a "recent" conversation or ask Codex to resume one.
type cliObservation struct {
	home    string
	loaded  map[string]bool
	threads map[string]cliDaemonThread
	owners  map[string]cliTUIProcess
	direct  map[int]cliTUIProcess // includes terminals still waiting in the native picker
}

// The local TUI may touch a zero-byte task-reference marker when opening
// a conversation. The file survives the terminal: it is a selection hint,
// never an owner. No directories, history, logs or marker bodies are read.
func cliOpenTime(home, id string) time.Time {
	if !filepath.IsAbs(home) || !taskIDPattern.MatchString(id) {
		return time.Time{}
	}
	dir := filepath.Join(home, "tui-thread-reference-capabilities")
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return time.Time{}
	}
	file, err := os.Lstat(filepath.Join(dir, id))
	if err != nil || !file.Mode().IsRegular() || file.Size() != 0 || file.ModTime().After(time.Now()) {
		return time.Time{}
	}
	return file.ModTime()
}

func (o *cliObservation) unchanged(ctx context.Context, p cliTUIProcess) bool {
	if o == nil || o.home == "" || p.selection.epoch != 0 {
		return true
	}
	key := cliTUIDirectoryKey(p.Cwd)
	for id, t := range o.threads {
		if ctx.Err() != nil {
			return false
		}
		if cliTUIDirectoryKey(t.Cwd) == key && !t.opened.Equal(cliOpenTime(o.home, id)) {
			return false
		}
	}
	return true
}

// A loaded thread is not a process. In particular a daemon can hold A after
// this terminal selected B or exited. Keep the last confirmed pairing stable
// across polls; activity on A must not claim the terminal again.
func observeCLITerminals(prev *cliObservation, home string, ids []string, rows []cliDaemonThread, terminals []cliTUIProcess) *cliObservation {
	o := &cliObservation{
		home: home, loaded: map[string]bool{}, threads: map[string]cliDaemonThread{},
		owners: map[string]cliTUIProcess{}, direct: map[int]cliTUIProcess{},
	}
	if prev != nil && prev.home != home {
		prev = nil
	}
	for _, id := range ids {
		o.loaded[id] = true
	}
	for _, t := range rows {
		t.opened = cliOpenTime(home, t.ID)
		o.threads[t.ID] = t
	}
	daemonDir := ""
	if home != "" {
		daemonDir = filepath.Join(home, "app-server-daemon", "workdir")
	}
	groups := make(map[string][]cliTUIProcess)
	reserved := map[string]bool{}
	add := func(id string, p cliTUIProcess) {
		if reserved[id] {
			delete(o.owners, id)
			return
		} // conflicting terminals
		reserved[id] = true
		o.owners[id] = p
	}
	for _, p := range terminals {
		key := cliTUIDirectoryKey(p.Cwd)
		if p.PID <= 4 || p.Created.IsZero() || key == "" {
			continue
		}
		if p.selection.epoch != 0 {
			// Only the session selected on this authenticated relay, including
			// when both pre- and post-resume IDs were already loaded.
			if t, ok := o.threads[p.selection.id]; ok && (cliTUIDirectoryKey(t.Cwd) == key ||
				daemonDir != "" && cliTUIDirectoryKey(t.Cwd) == cliTUIDirectoryKey(daemonDir)) {
				add(t.ID, p)
			}
			continue
		}
		o.direct[p.PID] = p
		groups[key] = append(groups[key], p)
	}
	var unmatched []cliTUIProcess
	for key, group := range groups {
		if o.ambiguousSwitch(prev, key, group, reserved) {
			continue
		}
		for _, p := range group {
			id, decided := o.choice(prev, key, p, len(group) == 1, reserved)
			if !decided {
				unmatched = append(unmatched, p)
				continue
			}
			if id != "" {
				add(id, p)
			}
		}
	}
	var candidates []cliDaemonThread
	for _, row := range rows {
		if !reserved[row.ID] {
			candidates = append(candidates, row)
		}
	}
	for id, p := range cliTUIOwners(candidates, unmatched, daemonDir) {
		add(id, p)
	}
	return o
}

// A new thread in a directory shared by existing direct terminals could
// belong to any of them. Revoke the ambiguous grants instead of guessing
// which terminal kept its prior thread. A new process is paired separately.
func (o *cliObservation) ambiguousSwitch(prev *cliObservation, key string, group []cliTUIProcess, reserved map[string]bool) bool {
	if prev == nil || len(group) < 2 {
		return false
	}
	for _, p := range group {
		if !sameCLITerminal(p, prev.direct[p.PID]) {
			return false
		}
	}
	for id, t := range o.threads {
		if reserved[id] || cliTUIDirectoryKey(t.Cwd) != key {
			continue
		}
		if !prev.loaded[id] || t.opened.After(prev.threads[id].opened) {
			return true
		}
	}
	return false
}

func (o *cliObservation) choice(prev *cliObservation, key string, p cliTUIProcess, unique bool, reserved map[string]bool) (string, bool) {
	continuous := prev != nil && sameCLITerminal(p, prev.direct[p.PID])
	prior := ""
	if continuous {
		for id, owner := range prev.owners {
			if sameCLITerminal(p, owner) {
				prior = id
				break
			}
		}
	}
	var newest time.Time
	opened, added := "", ""
	tied, ambiguous := false, false
	for id, t := range o.threads {
		if reserved[id] || cliTUIDirectoryKey(t.Cwd) != key {
			continue
		}
		if unique && !t.opened.Before(p.Created) && (!continuous || t.opened.After(prev.threads[id].opened)) {
			if newest.Before(t.opened) {
				newest, opened, tied = t.opened, id, false
			} else if newest.Equal(t.opened) {
				tied = true
			}
		}
		if continuous && !prev.loaded[id] && (t.nativeCLI || cliTerminalCanOwn(p, t)) {
			if added != "" {
				ambiguous = true
			}
			added = id
		}
	}
	if tied {
		return "", true
	}
	if opened != "" {
		// A later native /new still takes precedence over an older marker.
		for id, t := range o.threads {
			if !reserved[id] && id != opened && cliTUIDirectoryKey(t.Cwd) == key && t.CreatedAt.After(newest) && (!continuous || !prev.loaded[id]) {
				return "", false
			}
		}
		return opened, true
	}
	// A successful empty or inconclusive snapshot is evidence too. An idle
	// picker may load an older thread, while a tie must stay unbound until
	// there is new evidence, even if the next poll finds the same IDs.
	if continuous {
		if added != "" && unique && !ambiguous {
			return added, true
		}
		if _, ok := o.threads[prior]; ok && !ambiguous && !reserved[prior] {
			return prior, true
		}
		return "", true
	}
	if !unique && p.ResumeID != "" {
		if reserved[p.ResumeID] && o.owners[p.ResumeID].selection.epoch != 0 {
			return "", true
		}
		if t, ok := o.threads[p.ResumeID]; ok && cliTUIDirectoryKey(t.Cwd) == key {
			return p.ResumeID, true
		}
	}
	return "", false
}
