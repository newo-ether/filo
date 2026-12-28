package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"sync"

	"github.com/newo-ether/filo/internal/protocol"
)

// Only authenticated worker requests for one source can select a projection.
// Public discovery always reports the full live status. A scope check does not
// need to enumerate terminal histories, and it never supplies capabilities.
type sourceProjection string

const (
	fullDiscovery sourceProjection = ""
	sourceView    sourceProjection = "view"
	scopeFence    sourceProjection = "scope"
)

type sourceInfoContextKey struct{}

type sourceInfoResult struct {
	body json.RawMessage
	err  error
}

type sourceInfoKey struct {
	worker *UserWorker
	path   string
}

type sourceInfoSnapshot struct {
	all     bool
	mu      sync.Mutex
	workers map[sourceInfoKey]sourceInfoResult
}

// Discovery shares one private snapshot within a public info request. Nothing
// survives the request; mutations and later discovery always read fresh authority.
func withSourceInfoSnapshot(ctx context.Context, all bool) context.Context {
	return context.WithValue(ctx, sourceInfoContextKey{}, &sourceInfoSnapshot{
		workers: make(map[sourceInfoKey]sourceInfoResult), all: all,
	})
}

func sourceInfoBody(ctx context.Context, worker *UserWorker, id string, projection sourceProjection) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	snapshot, _ := ctx.Value(sourceInfoContextKey{}).(*sourceInfoSnapshot)
	// A private identity fence must not wait on unrelated clients.
	// Only public discovery asks for a full, ordered catalog.
	path := "/v1/info"
	if snapshot == nil || !snapshot.all {
		path += "?source=" + url.QueryEscape(id)
		if snapshot != nil && projection == scopeFence {
			// view() samples identity and capabilities in one round trip.
			projection = sourceView
		}
		if projection != fullDiscovery {
			path += "&projection=" + string(projection)
		}
	}
	if snapshot == nil {
		return worker.call(ctx, path, nil)
	}
	key := sourceInfoKey{worker, path}
	snapshot.mu.Lock()
	defer snapshot.mu.Unlock()
	if result, ok := snapshot.workers[key]; ok {
		return result.body, result.err
	}
	body, err := worker.call(ctx, path, nil)
	snapshot.workers[key] = sourceInfoResult{body: body, err: err}
	return body, err
}

func (s *Server) info(w *tracking, ctx context.Context, splitClients, serviceInstances, elevatedTerminals bool, only string, projection sourceProjection) error {
	ctx = withSourceInfoSnapshot(ctx, true)
	info := infoResponse{
		SupportsRawUploads:   s.uploads != nil,
		ServiceInfo:          protocol.CodexServiceInfo,
		Device:               s.hostname,
		SupportsSafeShutdown: s.shutdown != nil,
		Build:                currentBuildInfo("gateway"),
	}
	if s.identity != nil {
		info.SessionMode = s.identity.SessionMode
		info.Device = s.identity.Device
		if s.identity.SessionMode == "standalone" {
			info.Build.Component = "helper"
		}
	}
	if s.desktopStatus != nil && only == "" {
		value := s.desktopStatus()
		info.Desktop = &value
	}
	if s.adapters != nil {
		var descriptors []protocol.AdapterDescriptor
		for _, id := range s.adapterOrder {
			if only != "" && id != only {
				continue
			}
			// Older clients reject the entire host if even one source
			// falls outside their catalog. Keep their original projection.
			if (!splitClients && sourceProfiles[id].splitClient) || (!serviceInstances && sourceProfiles[id].systemOnly) ||
				(id == elevatedTerminalID && !elevatedTerminals) {
				continue
			}
			descriptors = append(descriptors, s.adapters[id].projectDescriptor(ctx, projection))
		}
		info.addSources(descriptors)
		if s.sessions == nil {
			info.ServiceInfo = protocol.ServiceInfo{ProtocolVersion: 2, SessionMode: "multi-source"}
			info.SupportsRawUploads = false
			info.Desktop = nil
		}
	}
	return s.respond(w, http.StatusOK, info)
}
