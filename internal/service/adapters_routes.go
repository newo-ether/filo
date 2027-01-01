package service

import (
	"context"
	"errors"
	"github.com/newo-ether/filo/internal/nativejson"
	"net/http"
	"strings"

	"github.com/newo-ether/filo/internal/protocol"
)

// No scope can be minted after the last terminal exits. Only the first
// catalog page remains meaningful, and no command can reach a native owner.
func (s *Server) routeIdleTerminal(w *tracking, r *http.Request, tail string) error {
	if tail == "sessions" && r.Method == http.MethodGet {
		if r.URL.Query().Get("cursor") != "" {
			return sourceAccessChanged()
		}
		return s.respond(w, http.StatusOK, protocol.SessionPage{Sessions: []protocol.Session{}})
	}
	if id, _, ok := sessionRoute("/v1/" + tail); ok && validSessionRef(id) {
		return protocol.ErrSessionGone
	}
	return s.respond(w, http.StatusNotImplemented, errorResponse{Error: sourceUnsupported().Error()})
}

func (v *adapterView) unsupported(w *tracking) error {
	return v.server.respond(w, http.StatusNotImplemented, errorResponse{Error: sourceUnsupported().Error()})
}

func (v *adapterView) route(w *tracking, r *http.Request, path string) error {
	ctx := withSourceReadScope(r.Context(), v.scope)
	r = r.Clone(ctx)
	switch path {
	case "/v1/sessions":
		switch r.Method {
		case http.MethodGet:
			if !v.Capabilities.History {
				return v.unsupported(w)
			}
			page, err := v.catalog(ctx, r.URL.Query().Get("cursor"))
			if err != nil {
				return err
			}
			return v.server.respond(w, http.StatusOK, page)
		case http.MethodPost:
			return v.create(w, r)
		}
	case "/v1/composer-preview":
		if r.Method == http.MethodPost {
			return v.composerPreview(w, r)
		}
	case "/v1/composer-tools":
		if r.Method == http.MethodGet {
			return v.composerTools(w, r)
		}
	case "/v1/models":
		if r.Method == http.MethodGet {
			if !v.Capabilities.Models {
				return v.unsupported(w)
			}
			models, err := v.Sessions.Models(ctx)
			if err != nil {
				return err
			}
			if err := v.check(ctx); err != nil {
				return err
			}
			return v.server.respond(w, http.StatusOK, modelsResponse{Models: models})
		}
	case "/v1/usage":
		if r.Method == http.MethodGet {
			if !v.Capabilities.Usage || v.Usage == nil {
				return v.unsupported(w)
			}
			usage, err := v.Usage(ctx)
			if err != nil {
				return err
			}
			if err := v.check(ctx); err != nil {
				return err
			}
			return v.server.respond(w, http.StatusOK, usage)
		}
	case "/v1/interactions":
		if r.Method != http.MethodGet || v.root.layer != "worker" {
			return v.unsupported(w)
		}
		return v.server.respond(w, http.StatusOK, v.nativeAlerts(ctx))
	case "/v1/sessions/status":
		return v.statuses(w, r)
	}
	if path == "/v1/uploads" || strings.HasPrefix(path, "/v1/uploads/") {
		return v.upload(w, r, path)
	}
	id, action, ok := sessionRoute(path)
	if !ok || !validSessionRef(id) || action == "queue-remove" && v.ID != "agora-desktop" {
		return v.server.respond(w, http.StatusNotFound, errorResponse{Error: "Not found"})
	}
	if action == "access" {
		if r.Method != http.MethodGet || v.root.layer != "worker" {
			return v.server.respond(w, http.StatusNotFound, errorResponse{Error: "Not found"})
		}
		if r.URL.Query().Get("nativeScopeId") != v.scope {
			return CodexRpcError("Native source identity changed; refresh sources", -32600)
		}
		access, err := v.access(ctx, id)
		if err != nil {
			return err
		}
		return v.server.respond(w, http.StatusOK, access)
	}
	if r.Method == http.MethodPost {
		return v.mutate(w, r, id, action)
	}
	if r.Method != http.MethodGet {
		return v.server.respond(w, http.StatusNotFound, errorResponse{Error: "Not found"})
	}
	if !v.Capabilities.History {
		return v.unsupported(w)
	}
	if action == "events" && !v.Capabilities.Live {
		return v.unsupported(w)
	}
	if (action == "payloads" || action == "topology" || action == "image") && !v.Capabilities.LazyMessages {
		return v.unsupported(w)
	}
	if action == "" && (r.URL.Query().Has("bodyRoles") || r.URL.Query().Has("bodyLimit") || r.URL.Query().Has("bodyQuery")) {
		return v.bodyHistory(w, r, id)
	}
	cursor := r.URL.Query().Get("cursor")
	if cursor != "" {
		var err error
		cursor, err = v.unseal("history", id, cursor)
		if err != nil {
			return err
		}
	}
	v.previewTools = v.root.layer != "worker" && v.Capabilities.LazyMessages && r.URL.Query().Get("toolDetails") == "lazy"
	key := v.key(id)
	switch action {
	case "":
		if v.root.layer == "worker" && r.URL.Query().Get("bodyProjection") == "1" && r.URL.Query().Get("includeActivity") != "true" && r.URL.Query().Get("includeMetadata") != "true" {
			ctx = protocol.WithBodyRead(ctx)
		}
		var page protocol.ConversationPage
		var err error
		if r.URL.Query().Get("includeMetadata") == "true" {
			page, err = v.server.payloads.Page(ctx, v.server.sessions, key, cursor, v.server.layer, nil)
		} else {
			page, err = ReadConversationPage(ctx, v.server.sessions, key, cursor, PageOptions{Activity: r.URL.Query().Get("includeActivity") == "true", Layer: v.server.layer})
		}
		if err != nil {
			return err
		}
		if err := v.check(ctx); err != nil {
			return err
		}
		return v.server.respond(w, http.StatusOK, v.projectPage(id, page))
	case "topology":
		page, err := v.server.payloads.Topology(ctx, v.server.sessions, key, cursor, v.server.layer)
		if err != nil {
			return err
		}
		if err := v.check(ctx); err != nil {
			return err
		}
		return v.server.respond(w, http.StatusOK, v.projectTopology(id, page))
	case "payloads":
		raw, err := queryValue(r.URL.Query(), "messages")
		if err != nil {
			return CodexRpcError("Invalid message identities", -32602)
		}
		requests, _ := payloadRequests(raw)
		value, err := v.server.payloads.Load(ctx, v.server.sessions, key, requests, v.server.layer, false)
		if err != nil {
			return err
		}
		if err := v.check(ctx); err != nil {
			return err
		}
		return v.server.respond(w, http.StatusOK, value)
	case "image":
		return v.server.image(w, r, key)
	case "events":
		view := r.URL.Query().Get("view")
		var source *ConversationPayloads
		if view == "topology" || view == "paged" {
			source = v.server.payloads
		}
		return v.server.stream(ctx, w, key, source, view == "paged")
	}
	return v.server.respond(w, http.StatusNotFound, errorResponse{Error: "Not found"})
}

func (v *adapterView) statuses(w *tracking, r *http.Request) error {
	if r.Method != http.MethodGet {
		return v.unsupported(w)
	}
	ids := strings.Split(r.URL.Query().Get("ids"), ",")
	if len(ids) == 0 || len(ids) > 12 {
		return CodexRpcError("Expected 1-12 session identities", -32602)
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !validSessionRef(id) || seen[id] {
			return CodexRpcError("Invalid session identities", -32602)
		}
		seen[id] = true
	}
	source, ok := v.Sessions.(StatusSource)
	if !ok {
		return v.unsupported(w)
	}
	statuses, err := source.Statuses(r.Context(), ids)
	if err != nil {
		return err
	}
	if err := v.check(r.Context()); err != nil {
		return err
	}
	return v.server.respond(w, http.StatusOK, statusesResponse{Statuses: statuses})
}

func (v *adapterView) expectedScope(ctx context.Context, input map[string]any) (context.Context, error) {
	expected, ok := input["nativeScopeId"].(string)
	delete(input, "nativeScopeId")
	if !ok || expected != v.scope {
		return ctx, CodexRpcError("Native source identity changed; refresh sources", -32600)
	}
	if err := v.check(ctx); err != nil {
		return ctx, err
	}
	return protocol.WithNativeScopeID(protocol.WithScopeValidation(ctx, v.check), v.scope), nil
}

func (v *adapterView) create(w *tracking, r *http.Request) error {
	if !v.Capabilities.Create {
		return v.unsupported(w)
	}
	input, err := readBody(r)
	if err != nil {
		return v.server.respond(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
	}
	ctx, err := v.expectedScope(r.Context(), input)
	if err != nil {
		return err
	}
	if raw, present := input["permission"]; present {
		mode := nativejson.Text(raw)
		if !v.permitsMode(mode) {
			return CodexRpcError("Invalid desktop permission", -32602)
		}
		ctx = context.WithValue(ctx, initialPermissionKey{}, mode)
		delete(input, "permission")
	}
	if _, present := input["accessBinding"]; present {
		return CodexRpcError("A new session cannot carry an existing binding", -32602)
	}
	if err := v.attachments(input, v.Capabilities); err != nil {
		return err
	}
	ids, wire, err := attachmentIDs(input)
	if err != nil {
		return err
	}
	if wire && v.root.layer != "worker" {
		return CodexRpcError("Attachment identities are invalid for this boundary", -32602)
	}
	carrier, structured := attachmentCarrier(v.Sessions)
	structured = structured && len(ids) > 0
	if structured && !v.Capabilities.Uploads {
		return CodexRpcError("Attachments are unsupported by this source/session", -32602)
	}
	var text, clientID string
	if structured {
		text, clientID, err = structuredText(input)
	} else {
		if wire {
			return CodexRpcError("Attachment identities are invalid for this boundary", -32602)
		}
		text, clientID, err = v.server.messageText(input)
	}
	if err != nil {
		return err
	}
	settings := protocol.SessionSettings{}
	if raw, present := input["settings"]; present {
		object, ok := raw.(map[string]any)
		if !ok {
			return errors.New("Expected settings object")
		}
		if err := settingsAllowed(object, v.Capabilities); err != nil {
			return err
		}
		settings, err = parseAdapterSettings(object, true)
		if err != nil {
			return err
		}
	}
	if err := v.check(ctx); err != nil {
		return err
	}
	var session protocol.Session
	var receipt protocol.SendReceipt
	if structured {
		session, receipt, err = carrier.CreateWithAttachments(ctx, text, ids, clientID, settings)
	} else {
		session, receipt, err = v.Sessions.Create(ctx, text, clientID, settings)
	}
	if err != nil {
		return err
	}
	if err := v.check(ctx); err != nil {
		return err
	}
	session.Access, err = v.access(ctx, session.ID)
	if err != nil {
		return err
	}
	return v.server.respond(w, http.StatusCreated, createSessionResponse{Session: session, SendReceipt: receipt})
}

func (v *adapterView) mutate(w *tracking, r *http.Request, id, action string) error {
	read := readBody
	if action == "queue-remove" {
		read = readQueueRemoval
	}
	input, err := read(r)
	if err != nil {
		return v.server.respond(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
	}
	token, ok := input["accessBinding"].(string)
	delete(input, "accessBinding")
	if !ok {
		return CodexRpcError("Native access binding is required", -32600)
	}
	binding, err := v.unseal("binding", id, token)
	if err != nil {
		return err
	}
	var access *protocol.SessionAccess
	if provider, ok := v.Sessions.(interface {
		CatalogAccess(context.Context, string) (protocol.SessionAccess, error)
	}); ok && (action == "rename" || action == "archive" || action == "unarchive") {
		catalog, readErr := provider.CatalogAccess(r.Context(), id)
		if readErr != nil {
			return readErr
		}
		catalogAccess, projectErr := v.projectAccess(id, catalog)
		if projectErr != nil {
			return projectErr
		}
		management := action == "rename" && catalogAccess.Capabilities.Rename ||
			action == "archive" && catalogAccess.Capabilities.Archive ||
			action == "unarchive" && catalogAccess.Capabilities.Archive
		if management && catalogAccess.Binding == token {
			access = catalogAccess
		}
	}
	if access == nil {
		access, err = v.access(r.Context(), id)
	}
	if err != nil {
		return err
	}
	if access == nil || access.Binding != token {
		// A refused desktop-idle grant names its own reason: the generic
		// "binding changed" rejection would hide whether the session moved on
		// or its idle evidence failed.
		if provider, ok := v.Sessions.(interface {
			IdleBindingMismatch(context.Context, string, string) error
		}); ok {
			if err := provider.IdleBindingMismatch(r.Context(), id, binding); err != nil {
				return err
			}
		}
		return CodexRpcError("Native access binding changed", -32600)
	}
	caps := access.Capabilities
	allowed := false
	controls := caps.Controls
	switch action {
	case "messages":
		allowed = caps.IdleSend || caps.ActiveSend == "native-steer"
	case "compact":
		allowed = controls.Compact && caps.IdleSend
	case "permission":
		allowed = controls.Permission
	case "answer":
		allowed = controls.Answer && caps.Live
	case "message-action":
		allowed = controls.MessageActions && caps.Live
	case "queue-remove":
		allowed = queueRemovalAllowed(v.ID, caps)
	case "stop":
		allowed = caps.Stop
	case "rename":
		allowed = caps.Rename
	case "archive":
		allowed = caps.Archive
	case "unarchive":
		allowed = controls.Restore && caps.Archive
	case "model":
		allowed = settingsAllowed(map[string]any{"model": true}, caps) == nil
	case "settings":
		allowed = len(caps.Settings) > 0
		if allowed {
			if err := settingsAllowed(input, caps); err != nil {
				return err
			}
		}
	}
	if !allowed {
		return v.unsupported(w)
	}
	if err := v.attachments(input, caps); err != nil {
		return err
	}
	// The worker wire key never belongs to a public client, and a session that
	// cannot carry attachments must refuse it before the native dispatch.
	if action == "messages" {
		if _, present := input["uploadIds"]; present && (v.root.layer != "worker" || !caps.Uploads) {
			return CodexRpcError("Attachment identities are invalid for this boundary", -32602)
		}
	}
	ctx := protocol.WithNativeScopeID(protocol.WithAccessBinding(protocol.WithScopeValidation(r.Context(), v.check), binding), v.scope)
	if err := v.check(ctx); err != nil {
		return err
	}
	if err := v.Sessions.(SessionAccessProvider).ValidateAccess(ctx, id, binding); err != nil {
		return err
	}
	if action == "permission" || action == "compact" {
		return v.desktopControl(w, ctx, id, action, input)
	}
	if action == "answer" {
		return v.answer(w, ctx, id, input)
	}
	if action == "message-action" {
		return v.messageAction(w, ctx, id, input)
	}
	if action == "queue-remove" {
		remover, ok := v.Sessions.(queueRemover)
		if !ok {
			return v.unsupported(w)
		}
		if err := remover.RemoveQueued(ctx, id, input["queueId"].(string)); err != nil {
			return err
		}
		return v.server.respond(w, http.StatusOK, actionReceipt{Accepted: true})
	}
	// mutateInput uses the original native surface. No source is selected again.
	native := &Server{sessions: v.Sessions, uploads: v.Uploads, expected: v.root.expected}
	return native.mutateInput(w, ctx, id, action, input, parseSessionPatch)
}

func settingsAllowed(input map[string]any, caps protocol.AdapterCapabilities) error {
	for field := range input {
		if field == "composer" && caps.Controls != nil && caps.Controls.Composer {
			continue
		}
		found := false
		for _, allowed := range caps.Settings {
			if field == allowed {
				found = true
				break
			}
		}
		if !found {
			return CodexRpcError("Setting is unsupported by this source/session", -32602)
		}
	}
	return nil
}

// attachments folds the optional upload identities of one payload. A missing
// key, a JSON null and an empty array all carry no attachment: clients that
// always send the field (or serialize null for "none") must not meet the
// upload wall, so the key is dropped before the payload travels further and
// no empty array reaches the native layer. Only a non-empty array is an
// actual attachment request and only then does the source capability gate it.
func (v *adapterView) attachments(input map[string]any, caps protocol.AdapterCapabilities) error {
	raw, present := input["attachments"]
	if !present {
		return nil
	}
	items, ok := raw.([]any)
	if !ok {
		if raw == nil {
			delete(input, "attachments")
			return nil
		}
		return errors.New("Invalid attachment identities")
	}
	if len(items) == 0 {
		delete(input, "attachments")
		return nil
	}
	if !caps.Uploads {
		return CodexRpcError("Attachments are unsupported by this source/session", -32602)
	}
	if len(items) > 16 {
		return errors.New("Invalid attachment identities")
	}
	ids := make([]any, 0, len(items))
	for _, item := range items {
		token, ok := item.(string)
		if !ok {
			return errors.New("Invalid attachment identity")
		}
		id, err := v.unseal("upload", "", token)
		if err != nil {
			return err
		}
		ids = append(ids, id)
	}
	input["attachments"] = ids
	return nil
}
