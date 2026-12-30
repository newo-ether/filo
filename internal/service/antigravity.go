package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

// The CLI and desktop publish separate per-process hub records. A host is
// authenticated only over its original, same-user loopback connection.
type gravityProvider struct {
	dir, kind  string
	client     *http.Client
	mu         sync.Mutex
	selections map[string]protocol.SettingsChange
}
type gravityHost struct {
	nativePeer
	token, identity string
	client          *http.Client
}

func openGravityCLI(_ string) snapshotProvider {
	return gravity("antigravity-cli", "cli", gravityTerminalImage)
}
func openGravityDesktop(_ string) snapshotProvider {
	return gravity("antigravity", "hub", gravityHubImage)
}
func gravity(profile, kind, image string) *gravityProvider {
	home, _ := os.UserHomeDir()
	return &gravityProvider{dir: filepath.Join(home, ".gemini", profile), kind: kind, client: localApplicationClient(image), selections: make(map[string]protocol.SettingsChange)}
}
func gravityCLICapabilities() protocol.AdapterCapabilities {
	c := snapshotCapabilities()
	c.Uploads = true
	c.IdleSend, c.Stop, c.Models = true, true, true
	c.Settings = []string{"model", "effort"}
	c.Controls.Answer = true
	return c
}
func gravityDesktopCapabilities() protocol.AdapterCapabilities {
	c := gravityCLICapabilities()
	c.Create = true
	return c
}

func (h gravityHost) call(ctx context.Context, method string, request, out any) error {
	data, err := json.Marshal(request)
	if err != nil || len(data) > 1<<20 {
		return sourceUnsupported()
	}
	endpoint := h.origin + "/exa.language_server_pb.LanguageServerService/" + method
	req, err := http.NewRequestWithContext(h.context(ctx), http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return sourceUnsupported()
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	req.Header.Set("X-Codeium-Csrf-Token", h.token)
	response, err := h.client.Do(req)
	if err != nil {
		return errors.New("Antigravity local service unavailable")
	}
	if page, ok := out.(*gravitySteps); ok {
		return page.decode(response)
	}
	return readSessionReply(response, out)
}

func (p *gravityProvider) readHost(name string, proofs func() map[uint32]uint64) (gravityHost, bool) {
	prefix := p.kind + "_"
	if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".json") {
		return gravityHost{}, false
	}
	port, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(name, prefix), ".json"), 10, 16)
	if err != nil || port == 0 {
		return gravityHost{}, false
	}
	f, err := openProfileFile(filepath.Join(p.dir, "daemon", name))
	if err != nil {
		return gravityHost{}, false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	var state struct {
		PID                      uint32
		HTTPPort                 uint16
		CsrfToken, SubclientType string
	}
	if err != nil || len(data) > 4096 || json.Unmarshal(data, &state) != nil ||
		state.SubclientType != p.kind || state.HTTPPort != uint16(port) || state.CsrfToken == "" || state.PID == 0 {
		return gravityHost{}, false
	}
	h := gravityHost{nativePeer{loopbackOrigin(state.HTTPPort), state.PID}, state.CsrfToken, providerIdentity(p.dir, name, string(data)), p.client}
	if !nativeProcessRunning(state.PID) {
		if p.kind != "cli" {
			return gravityHost{}, false
		}
		started := proofs()[state.PID]
		if started == 0 {
			return gravityHost{}, false
		}
		h.client = verifiedGravityClient(state.PID, started)
		if h.client == nil {
			return gravityHost{}, false
		}
		h.identity = providerIdentity(h.identity, strconv.FormatUint(started, 10))
	}
	return h, true
}

type gravitySummary struct {
	Summary, TrajectoryID, Status, TrajectoryType    string
	CreatedTime, LastModifiedTime, LastUserInputTime time.Time
	StepCount, LastUserInputStepIndex                int
	Workspaces                                       []struct{ WorkspaceFolderAbsoluteUri string }
}
type gravityRow struct {
	gravitySummary
	host     gravityHost
	id       string
	observer gravityObservation
}

// Both daemon clients can create a named idle cascade before the first prompt.
// Keep it addressable by lookup during Create.
func (r gravityRow) emptyDraft() bool {
	return r.Status == "CASCADE_RUN_STATUS_IDLE" && r.StepCount == 0 &&
		r.LastUserInputTime.IsZero() && r.LastUserInputStepIndex == 0
}

func (r gravityRow) session() protocol.Session {
	title := strings.TrimSpace(r.Summary)
	if title == "" {
		title = "Antigravity"
	}
	result := protocol.Session{ID: r.id, Title: protocol.Text(title), UpdatedAt: nativeSeconds(r.updated().UnixMilli())}
	if len(r.Workspaces) > 0 {
		result.Cwd = gravityPath(r.Workspaces[0].WorkspaceFolderAbsoluteUri)
	}
	return result
}
func (r gravityRow) updated() time.Time {
	if r.LastModifiedTime.IsZero() {
		return r.CreatedTime
	}
	return r.LastModifiedTime
}
func (r gravityRow) active() bool {
	return r.Status == "CASCADE_RUN_STATUS_RUNNING" || r.Status == "CASCADE_RUN_STATUS_WAITING"
}
func (p *gravityProvider) owns(h gravityHost, id string) bool {
	return uuidPattern.MatchString(id) && (p.kind == "hub" || holdsPresence(filepath.Join(p.dir, "presence", id+".lock"), h.pid))
}

type gravityDirectory struct {
	scope string
	hosts []gravityHost
	rows  map[string]gravityRow
}

func (p *gravityProvider) directory(ctx context.Context) (gravityDirectory, error) {
	var result gravityDirectory
	if !filepath.IsAbs(p.dir) {
		return result, sourceUnsupported()
	}
	files, err := os.ReadDir(filepath.Join(p.dir, "daemon"))
	if err != nil && !(p.kind == "cli" && os.IsNotExist(err) && p.terminalDirectory()) {
		return result, sourceUnsupported()
	}
	parts := []string{p.kind}
	failed := false
	seen := map[string]bool{}
	result.rows = make(map[string]gravityRow)
	proofs := sync.OnceValue(func() map[uint32]uint64 { return terminalProofs(ctx, "antigravity-cli") })
	for _, f := range files {
		if !f.Type().IsRegular() {
			continue
		}
		h, ok := p.readHost(f.Name(), proofs)
		if !ok {
			continue
		}
		if len(result.hosts) >= 32 {
			return gravityDirectory{}, sourceUnsupported()
		}
		var listed struct{ TrajectorySummaries map[string]gravitySummary }
		if err := h.call(ctx, "GetAllCascadeTrajectories", struct{}{}, &listed); err != nil {
			if ctx.Err() != nil {
				return gravityDirectory{}, ctx.Err()
			}
			failed = true
			continue
		}
		parts = append(parts, h.identity)
		result.hosts = append(result.hosts, h)
		for id, s := range listed.TrajectorySummaries {
			if !p.owns(h, id) || s.TrajectoryType != "CORTEX_TRAJECTORY_TYPE_CASCADE" || s.StepCount < 0 || s.StepCount > 10000000 {
				continue
			}
			if seen[id] {
				delete(result.rows, id)
				continue
			}
			seen[id] = true
			result.rows[id] = gravityRow{gravitySummary: s, host: h, id: id}
		}
	}
	if p.kind == "cli" {
		if err := p.addTerminals(ctx, &result, seen); err != nil {
			return gravityDirectory{}, err
		}
		// The set of open terminals changes independently. Pin each host in
		// its row grant so opening a sibling does not reset other clients.
		parts = []string{p.kind, "local", p.dir}
	}
	if p.kind == "cli" && len(result.rows) == 0 && len(seen) == 0 && !failed {
		return gravityDirectory{}, protocol.ErrSessionGone
	}
	if (p.kind == "hub" && len(result.hosts) == 0) || (p.kind == "cli" && len(result.rows) == 0) {
		return gravityDirectory{}, sourceUnsupported()
	}
	result.scope = providerIdentity(parts...)
	if expected := protocol.NativeScopeID(ctx); expected != "" && expected != result.scope {
		return gravityDirectory{}, sourceAccessChanged()
	}
	return result, nil
}

func (p *gravityProvider) Scope(ctx context.Context) (string, error) {
	bounded, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	state, err := p.directory(bounded)
	return state.scope, err
}
func (p *gravityProvider) lookup(ctx context.Context, id string) (gravityRow, error) {
	if !uuidPattern.MatchString(id) {
		return gravityRow{}, sourceUnsupported()
	}
	d, err := p.directory(ctx)
	if err != nil {
		return gravityRow{}, err
	}
	r, ok := d.rows[id]
	if !ok {
		return gravityRow{}, protocol.ErrSessionGone
	}
	if r.observer != nil {
		return gravityRow{}, sourceUnsupported()
	}
	if grant := r.sessionGrant(d.scope, p.kind); grant != nil {
		if b := protocol.AccessBinding(ctx); b != "" && b != grant.Binding {
			return gravityRow{}, sourceAccessChanged()
		}
	}
	return r, nil
}
func (p *gravityProvider) Catalog(ctx context.Context, cursor string) (protocol.SessionPage, error) {
	var page protocol.SessionPage
	d, err := p.directory(ctx)
	if err != nil {
		return page, err
	}
	return d.catalog(p.kind, cursor)
}

func (d gravityDirectory) catalog(kind, cursor string) (protocol.SessionPage, error) {
	rows := make([]gravityRow, 0, len(d.rows))
	for _, r := range d.rows {
		// CLI rows already passed the per-session presence lock check. A live
		// terminal can be idle before a trajectory has recorded its first step.
		if kind != "cli" && r.emptyDraft() {
			continue
		}
		rows = append(rows, r)
	}
	sortNativeCatalog(rows, func(r *gravityRow) (time.Time, string) { return r.updated(), r.id })
	rows, err := catalogFrom(rows, cursor, func(r *gravityRow) string { return r.id })
	if err != nil {
		return protocol.SessionPage{}, err
	}
	page := protocol.SessionPage{Sessions: []protocol.Session{}}
	for _, r := range rows {
		if catalogFull(&page, r.id) {
			break
		}
		s := r.session()
		s.Access = r.sessionGrant(d.scope, kind)
		appendCatalogSession(&page, s, nativeStatus(r.id, r.active()))
	}
	return page, nil
}
