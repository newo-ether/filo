package claude

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Desktop can attach after the classic lifecycle event. Its exact native
// host/engine mapping qualifies a bounded lookup of that engine's transcript;
// it never admits another session, a CLI source or native control.
func (a *Adapter) discoverDesktopTranscript(ctx context.Context, id string) {
	a.mu.Lock()
	r, err := a.findLocked(id)
	if err != nil || r.origin != "desktop" || r.transcript != "" {
		a.mu.Unlock()
		return
	}
	nonce := r.nonce
	a.mu.Unlock()
	identity := resolveDesktopIdentity(ctx, id)
	if identity == nil {
		return
	}
	path := nativeTranscriptPath(ctx, id)
	if path == "" || !identity.unchanged() || ctx.Err() != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	r, err = a.findLocked(id)
	if err == nil && r.nonce == nonce && r.origin == "desktop" && r.transcript == "" {
		r.transcript = path
	}
}

// A bridge restart can re-register an open terminal before the next classic
// hook supplies its transcript path. Probe once per live registration. No
// transcript creates a session, establishes idle state or enables a control.
func (a *Adapter) discoverTerminalTranscript(ctx context.Context, id string) {
	a.mu.Lock()
	r, err := a.findLocked(id)
	if err != nil || r.origin != "terminal" || r.transcript != "" || r.transcriptProbed || !filepath.IsAbs(r.cwd) {
		a.mu.Unlock()
		return
	}
	nonce, cwd, cutoff := r.nonce, r.cwd, r.registered.UnixMilli()
	a.mu.Unlock()

	path := nativeTranscriptPath(ctx, id)
	if path != "" && !terminalTranscriptMatches(ctx, path, id, cwd, cutoff) {
		path = ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	r, err = a.findLocked(id)
	if ctx.Err() == nil && err == nil && r.nonce == nonce && r.origin == "terminal" && r.cwd == cwd && r.transcript == "" {
		r.transcriptProbed = true
		r.transcript = path
	}
}

func terminalTranscriptMatches(ctx context.Context, path, id, cwd string, cutoff int64) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	// Inspect only the newest complete, primary conversation row. Ignore any
	// partial native write and do not infer a match from a directory name.
	start := max(int64(0), info.Size()-(2<<20))
	data := make([]byte, info.Size()-start)
	if _, err := file.ReadAt(data, start); err != nil {
		return false
	}
	for end := bytes.LastIndexByte(data, '\n'); end > 0 && ctx.Err() == nil; {
		begin := bytes.LastIndexByte(data[:end], '\n') + 1
		if begin == 0 && start != 0 {
			break
		}
		row, valid := parseTranscriptRecord(data[begin:end], id, "terminal", cutoff)
		if valid {
			if row.Entrypoint != "cli" || !filepath.IsAbs(row.Cwd) {
				return false
			}
			x, y := filepath.Clean(row.Cwd), filepath.Clean(cwd)
			return x == y || runtime.GOOS == "windows" && strings.EqualFold(x, y)
		}
		end = begin - 1
	}
	return false
}

func nativeTranscriptPath(ctx context.Context, id string) string {
	if !nativeUUID.MatchString(id) {
		return ""
	}
	home := os.Getenv("CLAUDE_CONFIG_DIR")
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		home = filepath.Join(user, ".claude")
	}
	root := filepath.Join(home, "projects")
	directory, err := os.Open(root)
	if err != nil {
		return ""
	}
	projects, err := directory.ReadDir(1025)
	directory.Close()
	if err != nil && err != io.EOF || len(projects) > 1024 {
		return ""
	}
	var found string
	for _, project := range projects {
		if ctx.Err() != nil {
			return ""
		}
		if !project.IsDir() || project.Type()&os.ModeSymlink != 0 {
			continue
		}
		candidate := filepath.Join(root, project.Name(), id+".jsonl")
		info, err := os.Lstat(candidate)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return ""
		}
		path, err := scopedTranscriptPath(candidate, id)
		if err != nil {
			return ""
		}
		if found != "" {
			return "" // Multiple project copies cannot establish one native store.
		}
		found = path
	}
	return found
}
