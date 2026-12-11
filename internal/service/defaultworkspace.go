package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/newo-ether/filo/internal/history"
)

// defaultWorkspaceExcludedPrefixes keeps a stale thread working directory from
// ever landing a new session inside a protected system location. Matching is
// case-insensitive on Windows and compares whole path segments only.
var defaultWorkspaceExcludedPrefixes = []string{
	`C:\Program Files`, `C:\Windows`, `C:\ProgramData`, `C:\$Recycle.Bin`,
}

// SetDefaultWorkspace installs the resolver for the workspace one brand new
// task starts in. An unset resolver, or a resolution that fails at every
// level, leaves the native executor default untouched.
func (s *TaskSessions) SetDefaultWorkspace(workspace func(context.Context) (string, error)) {
	s.workspace = workspace
}

// newDefaultWorkspace resolves the workspace one new desktop session starts
// in: the most recent working directory this account actually used in a live
// thread, validated against protected locations, with the Codex documents
// folder and then the user profile as fallbacks. A failure at every level
// yields the empty string, which leaves the native default in place.
func newDefaultWorkspace(home func(context.Context) (string, error)) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		root, err := home(ctx)
		if err != nil {
			return "", err
		}
		if cwd, ok := recentThreadWorkspace(ctx, root); ok {
			return cwd, nil
		}
		if fallback, ok := codexDocumentWorkspace(); ok {
			return fallback, nil
		}
		profile, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return profile, nil
	}
}

// recentThreadWorkspace reads the catalog of one native home and returns the
// newest working directory a live thread actually ran in. Threads without a
// usable directory are skipped, so an old stale row never wins over a newer
// good one.
func recentThreadWorkspace(ctx context.Context, root string) (string, bool) {
	db, err := history.OpenDatabase(ctx, root, history.Catalog)
	if err != nil {
		return "", false
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, "SELECT cwd FROM threads WHERE archived=0 AND COALESCE(cwd,'')<>'' ORDER BY updated_at DESC LIMIT 20")
	if err != nil {
		return "", false
	}
	defer rows.Close()
	for rows.Next() {
		var cwd string
		if err := rows.Scan(&cwd); err != nil {
			return "", false
		}
		if workspaceUsable(cwd) {
			return cwd, true
		}
	}
	return "", false
}

// workspaceUsable reports whether one thread working directory may host a new
// session: an absolute path outside every protected prefix that still exists
// as a directory on this machine.
func workspaceUsable(cwd string) bool {
	if !filepath.IsAbs(cwd) {
		return false
	}
	cleaned := strings.ToLower(strings.TrimRight(filepath.Clean(cwd), `\/`))
	for _, prefix := range defaultWorkspaceExcludedPrefixes {
		excluded := strings.ToLower(prefix)
		if cleaned == excluded || strings.HasPrefix(cleaned, excluded+`\`) {
			return false
		}
	}
	info, err := os.Stat(cwd)
	return err == nil && info.IsDir()
}

// codexDocumentWorkspace returns the Codex documents folder the native desktop
// itself points new projects at, and only while it exists.
func codexDocumentWorkspace() (string, bool) {
	profile, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}
	candidate := filepath.Join(profile, "Documents", "Codex")
	info, err := os.Stat(candidate)
	if err != nil || !info.IsDir() {
		return "", false
	}
	return candidate, true
}
