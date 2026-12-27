package service

import (
	"context"
	"github.com/newo-ether/filo/internal/codex"
	"github.com/newo-ether/filo/internal/nativejson"
	"github.com/newo-ether/filo/internal/protocol"
	"net/http"
	"slices"
)

type desktopController interface {
	DesktopControl(context.Context, string, string, map[string]any) error
}

func (v *adapterView) permitsMode(mode string) bool {
	if v.Capabilities.Controls == nil || !v.Capabilities.Controls.Permission {
		return false
	}
	catalog := v.Capabilities.PermissionCatalog
	if catalog != nil && !slices.Contains(catalog.Modes, mode) {
		return false
	}
	switch v.Family {
	case "deepseek":
		// Preserve only the two modes understood by earlier DSH owners.
		return harnessPreset(mode) != "" && (catalog != nil || mode == "ask" || mode == "full")
	case "codex":
		return codex.PermissionPreset(mode) != nil
	}
	return false
}

func (v *adapterView) desktopControl(w *tracking, ctx context.Context, id, action string, input map[string]any) error {
	target, ok := v.Sessions.(desktopController)
	if !ok {
		return v.unsupported(w)
	}
	if action == "compact" && len(input) != 0 || action == "permission" && (len(input) != 1 || !v.permitsMode(nativejson.Text(input["mode"]))) {
		return CodexRpcError("Invalid desktop control", -32602)
	}
	if err := target.DesktopControl(ctx, id, action, input); err != nil {
		return err
	}
	return v.server.respond(w, http.StatusOK, map[string]bool{"accepted": true})
}
func (source *userSource) DesktopControl(ctx context.Context, id, action string, input map[string]any) error {
	return source.confirmMutation(ctx, id, action, input, "accepted")
}
func (s *privateTaskSource) DesktopControl(ctx context.Context, id, action string, input map[string]any) error {
	if protocol.AccessBinding(ctx) == "" {
		return taskAccessChanged()
	}
	ctx, err := s.mutationContext(ctx, id, true)
	if err != nil {
		return err
	}
	return s.TaskSessions.codexControl(ctx, id, action, input)
}

func (s *TaskSessions) codexControl(ctx context.Context, id, action string, input map[string]any) error {
	return s.mutation(func() error {
		entry, err := s.acquire(ctx, id, true)
		if err != nil {
			return err
		}
		if entry == nil {
			return notReady()
		}
		release, err := s.bindTaskMutation(ctx, id, entry)
		if err != nil {
			return err
		}
		defer release()
		if action == "compact" {
			snap, err := entry.sessions.Snapshot(id)
			if err != nil {
				return err
			}
			if snap.Page.Runtime == nil || snap.Page.Runtime.Status != "idle" || snap.Page.Runtime.ActiveTurnID != nil {
				return activeTurnChanged()
			}
			_, err = entry.native.Request("thread/compact/start", map[string]any{"threadId": id})
			if err != nil {
				return err
			}
		} else if action == "permission" {
			if err := entry.sessions.SetPermission(id, nativejson.Text(input["mode"])); err != nil {
				return err
			}
		} else {
			return taskAccessChanged()
		}
		s.notifyChanged(id)
		return nil
	})
}

type initialPermissionKey struct{}

func initialPermission(ctx context.Context) string {
	value, _ := ctx.Value(initialPermissionKey{}).(string)
	return value
}
