// Package claude observes explicitly opted-in official Claude Code Mods. It never
// spawns a native session, injects terminal input or manufactures input receipts.
package claude

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"regexp"
	"sync"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

const (
	DefaultTTL      = 15 * time.Second
	maxSessions     = 16
	maxBody         = 4 << 20
	maxRows         = 128
	maxSessionBytes = 8 << 20
	maxRowBytes     = 24 << 10
	maxEvents       = 24
	bridgePrefix    = "/claude-mod/v1/"
)

var opaque = regexp.MustCompile(`^[A-Za-z0-9_-]{1,256}$`)
var nativeUUID = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var tokenPattern = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)

// Config belongs to the existing selected-user helper. Token is a distinct
// private Mod secret, never the public service bearer. Origin selects one native surface.
type Config struct {
	Token         string
	NativeScopeID string
	Origin        string
	TTL           time.Duration
	OnChange      func(nativeSessionID string)
}

type BridgeStatus struct {
	State string
	Error *string
}

// Adapter is both the native SessionAPI and the authenticated loopback handler.
// State is bounded in memory and discarded on helper restart. Conversation
// history reads native records through a source-qualified transcript path.
// Native transcripts are never written. Separate registrations cannot assert account continuity.
type Adapter struct {
	mu                sync.Mutex
	token             string
	scope             string
	origin            string
	ttl               time.Duration
	onChange          func(string)
	now               func() time.Time
	registrations     map[string]*registration
	terminalObservers map[string]terminalObserver
	// catalog caches the native Desktop listing behind the newest desktop
	// registration. It is observation data, never an execution grant.
	catalog       []catalogEntry
	catalogAt     time.Time
	catalogAnchor string
	engineToHost  map[string]string
	hostToEngine  map[string]string
}

type registration struct {
	nativeID  string
	nonce     string
	instance  string
	canonical string
	cwd       string
	origin    string
	// headless marks a Desktop registration whose engine has no mounted
	// surface. It receives direct control but never the catalog anchor slot.
	headless          bool
	version           string
	expires           time.Time
	registered        time.Time
	updated           time.Time
	sequence          uint64
	lastDigest        [32]byte
	rows              []observedRow
	rowBytes          int
	dropped           bool
	status            string
	activeTurn        string
	approval          *protocol.Question
	hooks             []*desktopHook
	activeHasUser     bool
	title             *protocol.Text
	renameReadback    *protocol.Text
	transcript        string
	transcriptProbed  bool
	metadata          string
	completedTurn     string
	modelOptions      []string
	model             *string
	effort            *string
	contextTokens     *float64
	contextWindow     *float64
	canStop           bool
	canInput          bool
	canSettings       bool
	inputs            []modInput
	settingsAfterTurn string
	settingsChange    *protocol.SettingsChange
	requestRevision   uint64
	discovery         *desktopDiscovery
	pending           *pendingModCommand
	// catalog is the second, independent command slot. Only the newest desktop
	// registration (the anchor) ever carries it; terminal slots stay single.
	catalog *pendingModCommand
}

type observedRow struct {
	UUID     string        `json:"uuid"`
	Role     string        `json:"role"`
	Text     protocol.Text `json:"text"`
	TurnID   string
	NativeID string
	ClientID *string
	Activity *protocol.Activity
}

func New(config Config) (*Adapter, error) {
	if config.Origin == "" {
		config.Origin = "terminal"
	}
	if config.Origin != "terminal" && config.Origin != "desktop" {
		return nil, errors.New("Claude Mod bridge requires a terminal or desktop origin")
	}
	if !tokenPattern.MatchString(config.Token) || !opaque.MatchString(config.NativeScopeID) {
		return nil, errors.New("Claude Mod bridge requires a private 256-bit token and opaque native scope")
	}
	if config.TTL == 0 {
		config.TTL = DefaultTTL
	}
	if config.TTL < 3*time.Second || config.TTL > time.Minute {
		return nil, errors.New("Claude Mod bridge TTL must be between 3 and 60 seconds")
	}
	return &Adapter{token: config.Token, scope: config.NativeScopeID, origin: config.Origin, ttl: config.TTL,
		onChange: config.OnChange, now: time.Now, registrations: make(map[string]*registration),
		engineToHost: make(map[string]string), hostToEngine: make(map[string]string)}, nil
}

// Capabilities is the source ceiling. Native Stop still requires a live Mod
// registration, its abort API, an exact active turn and terminal confirmation.
func Capabilities() protocol.AdapterCapabilities {
	return protocol.AdapterCapabilities{History: true, Live: true, Stop: true, IdleSend: true, ActiveSend: "native-steer",
		Controls: &protocol.SessionControls{Answer: true}, Settings: []string{"effort"}, HistoryMode: "bounded", LazyMessages: true}
}

// DesktopCapabilities is the supported source ceiling. Every Rename still needs
// a live Desktop registration, exact access binding and current native mapping.
// Archive is declared because the native catalog exposes archive_session and
// unarchive_session; a row still gates each call on its own live listing.
func DesktopCapabilities() protocol.AdapterCapabilities {
	caps := Capabilities()
	caps.Rename = true
	caps.Archive = true
	caps.Controls.Restore = true
	return caps
}

func (a *Adapter) Descriptor() protocol.AdapterDescriptor {
	status := a.Status()
	id, origin := "claude-code", "cli"
	caps := Capabilities()
	if a.origin == "desktop" {
		id, origin = "claude-desktop", "desktop"
		caps = DesktopCapabilities()
	}
	return protocol.AdapterDescriptor{ID: id, Family: "claude", Origin: origin,
		State: status.State, Error: status.Error, NativeScopeID: a.scope, Capabilities: caps}
}

func (a *Adapter) Status() BridgeStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pruneLocked()
	if len(a.registrations) > 0 {
		return BridgeStatus{State: "connected"}
	}
	reason := "claude_mod_not_registered"
	return BridgeStatus{State: "unavailable", Error: &reason}
}

// Each native terminal Mod instance has a single mounted session. Keep its
// generation for one lease after detach so a late register cannot reclaim it.
const maxTerminalObservers = 8 * maxSessions

type terminalObserver struct {
	session     string
	generation  uint64
	retainUntil time.Time
}

func (a *Adapter) removeRegistrationLocked(id string) {
	r := a.registrations[id]
	notifyModCommand(r)
	delete(a.registrations, id)
	if owner, ok := a.terminalObservers[r.instance]; ok && owner.session == id {
		owner.session = ""
		owner.retainUntil = a.now().Add(a.ttl)
		a.terminalObservers[r.instance] = owner
	}
}

func (a *Adapter) pruneLocked() {
	now := a.now()
	for id, r := range a.registrations {
		if !now.Before(r.expires) {
			a.removeRegistrationLocked(id)
		}
	}
	for instance, owner := range a.terminalObservers {
		if owner.session == "" && !now.Before(owner.retainUntil) {
			delete(a.terminalObservers, instance)
		}
	}
}

func (a *Adapter) findLocked(id string) (*registration, error) {
	a.pruneLocked()
	r := a.registrations[id]
	if r == nil {
		return nil, protocol.ErrSessionGone
	}
	return r, nil
}

func (a *Adapter) changed(id string) {
	if a.onChange == nil {
		return
	}
	if a.origin == "desktop" {
		a.mu.Lock()
		host, ok := a.engineToHost[id]
		a.mu.Unlock()
		if ok {
			id = host
		}
	}
	a.onChange(id)
}

func randomNonce() (string, error) {
	var data [32]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data[:]), nil
}

func (a *Adapter) canonical(id, nonce string) string {
	mac := hmac.New(sha256.New, []byte(a.token))
	mac.Write([]byte(a.scope + "\x00" + id + "\x00" + nonce))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (a *Adapter) accessLocked(r *registration) protocol.SessionAccess {
	return protocol.SessionAccess{NativeScopeID: a.scope, CanonicalSessionRef: r.canonical,
		Binding: r.nonce, Capabilities: a.registrationCapabilities(r)}
}
