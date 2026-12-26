package codex

import (
	"errors"
	"github.com/newo-ether/filo/internal/nativejson"
)

func PermissionPreset(mode string) map[string]any {
	profile, policy, reviewer := ":workspace", "on-request", "user"
	switch mode {
	case "ask":
	case "guardian":
		reviewer = "guardian_subagent"
	case "full":
		profile, policy = ":danger-full-access", "never"
	default:
		return nil
	}
	return map[string]any{"permissions": profile, "approvalPolicy": policy, "approvalsReviewer": reviewer}
}
func readPermission(fields map[string]any) string {
	profile := nativejson.Text(fields["permissions"])
	if profile == "" {
		p, _ := nativejson.Fields(fields["activePermissionProfile"])
		profile = nativejson.Text(p["id"])
	}
	if profile == "" {
		p, _ := nativejson.Fields(fields["sandbox"])
		if p == nil {
			p, _ = nativejson.Fields(fields["sandboxPolicy"])
		}
		switch p["type"] {
		case "dangerFullAccess":
			profile = ":danger-full-access"
		case "workspaceWrite":
			profile = ":workspace"
		}
	}
	reviewer := fields["approvalsReviewer"]
	if reviewer == "auto_review" {
		reviewer = "guardian_subagent"
	}
	for _, mode := range []string{"ask", "guardian", "full"} {
		want := PermissionPreset(mode)
		if profile == want["permissions"] && fields["approvalPolicy"] == want["approvalPolicy"] && reviewer == want["approvalsReviewer"] {
			return mode
		}
	}
	return ""
}
func (s *NativeTaskSession) SetPermission(id, mode string) error {
	params := PermissionPreset(mode)
	if params == nil {
		return errors.New("Invalid permission preset")
	}
	params["threadId"] = id
	s.mu.Lock()
	attachment, version := s.attached[id], s.settingsVersion[id]
	s.mu.Unlock()
	if attachment == nil {
		return errors.New("Native session is unavailable")
	}
	result, err := s.rpc.Request("thread/settings/update", params)
	if err != nil {
		var native *RpcError
		if !errors.As(err, &native) || !native.RequiresTurnStart {
			return err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.attached[id] != attachment || s.settingsVersion[id] != version {
			return errors.New("Native session changed")
		}
		s.pendingPermissions[id] = mode
		return nil
	}
	s.mu.Lock()
	delete(s.pendingPermissions, id)
	s.mu.Unlock()
	fields, _ := nativejson.Fields(result)
	if values, ok := nativejson.Fields(fields["threadSettings"]); ok {
		if nativejson.Text(fields["threadId"]) != id || readPermission(values) != mode {
			return errors.New("Native permission outcome is unconfirmed")
		}
		s.Receive("thread/settings/updated", fields)
	}
	return nil
}
