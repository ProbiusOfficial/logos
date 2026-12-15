// Package api exposes the Logos engine to the desktop shell (Wails bindings),
// the headless HTTP server and the local RAW takeover endpoint.
package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"logos/internal/audit"
	"logos/internal/model"
	"logos/internal/payload"
	"logos/internal/plugins"
	"logos/internal/services"
	"logos/internal/store"
	"logos/internal/transport"
	"logos/internal/tunnel"
)

// Options configures a Core instance.
type Options struct {
	DataDir  string
	Mode     string // "desktop" | "headless"
	Version  string
	SeedDemo bool
}

// Core is the central engine object bound to the frontend.
type Core struct {
	opts    Options
	dataDir string
	mode    string
	version string

	store    *store.Store
	audit    *audit.Log
	tunnels  *tunnel.Manager
	services *services.Manager
	plugins  *plugins.Host

	// mu guards the event emitter, sequence counter and shutdown flag.
	mu      sync.Mutex
	emitter func(model.Event)
	seq     int64
	closed  bool

	// dataMu serializes read-modify-write cycles on stored documents.
	dataMu sync.Mutex

	// rawMu guards the RAW takeover endpoint state and token.
	rawMu      sync.Mutex
	rawEnabled bool
	rawToken   string
	rawServer  *http.Server
	rawLn      net.Listener
	rawRunning bool
	// headlessRawAddr overrides the advertised RAW endpoint in headless mode
	// so it always matches the port the combined UI/API/RAW server listens on.
	headlessRawAddr string
	// desktopRawAddr is the address the desktop RAW listener actually bound to
	// (which may differ from settings.RawAddr after a port-conflict fallback).
	desktopRawAddr string

	// screenMu guards per-session terminal ring buffers.
	screenMu sync.Mutex
	screens  map[string]*screenBuffer

	// httpMu guards single-port HTTP stable-shell connections.
	httpMu    sync.Mutex
	httpConns map[string]*httpStableConn

	// stableFileMu guards in-band stable-shell file request waiters.
	stableFileMu      sync.Mutex
	stableFileWaiters map[string]chan stableFileResponse

	// Self-update state; the function hooks are overridden in tests so the
	// replace/relaunch path never exits the test process.
	updateMu       sync.Mutex
	updating       bool
	updateExe      func() (string, error)
	updateExit     func(int)
	updateRelaunch func(exe string, args []string, dir string) error
}

// NewCore creates the engine, initializing the data directory, store, audit
// log, managers and demo seed (when requested and the store is empty). It does
// not open any network listener.
func NewCore(opts Options) (*Core, error) {
	if strings.TrimSpace(opts.DataDir) == "" {
		opts.DataDir = "data"
	}
	if opts.Mode == "" {
		opts.Mode = "desktop"
	}
	if opts.Version == "" {
		opts.Version = model.Version
	}
	dataDir := opts.DataDir

	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("logos: create data dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "run"), 0o755); err != nil {
		return nil, fmt.Errorf("logos: create run dir: %w", err)
	}
	pluginsDir := filepath.Join(dataDir, "plugins")
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		return nil, fmt.Errorf("logos: create plugins dir: %w", err)
	}

	st, err := store.Open(dataDir)
	if err != nil {
		return nil, err
	}
	al, err := audit.Open(dataDir)
	if err != nil {
		_ = st.Close()
		return nil, err
	}

	c := &Core{
		opts:              opts,
		dataDir:           dataDir,
		mode:              opts.Mode,
		version:           opts.Version,
		store:             st,
		audit:             al,
		screens:           map[string]*screenBuffer{},
		httpConns:         map[string]*httpStableConn{},
		stableFileWaiters: map[string]chan stableFileResponse{},
	}
	c.tunnels = tunnel.NewManager(c.onTunnelNotify)
	c.tunnels.SetStableFrameHandler(c.dispatchStableFileFrame)
	c.reconcileStableSessions()
	c.services = services.NewManager()
	c.plugins = plugins.NewHost(pluginsDir)
	_ = c.plugins.InstallSamples()

	// Default settings are written once, on first run.
	if _, ok := st.Get(store.ColSettings, "default"); !ok {
		if err := st.Put(store.ColSettings, "default", model.DefaultSettings()); err != nil {
			c.Shutdown()
			return nil, err
		}
	}

	// Demo seed only when requested and the store has no user data yet.
	seeded := false
	oldSeeded := false
	if raw, ok := st.Get(store.ColMeta, "core"); ok {
		var old struct {
			Seeded bool `json:"seeded"`
		}
		if json.Unmarshal(raw, &old) == nil {
			oldSeeded = old.Seeded
		}
	}
	if opts.SeedDemo && storeIsEmpty(st) {
		if err := c.seedDemo(); err != nil {
			c.Shutdown()
			return nil, err
		}
		seeded = true
	}
	_ = st.Put(store.ColMeta, "core", map[string]any{
		"version": c.version,
		"mode":    c.mode,
		"seeded":  seeded || oldSeeded,
	})

	// Restore the takeover switch. The token is always rotated per process
	// start; Start()/ServeHeadless make the endpoint reachable.
	if s := c.GetSettings(); s.RawEnabled {
		token := randomHex(16)
		c.rawMu.Lock()
		c.rawEnabled = true
		c.rawToken = token
		c.rawMu.Unlock()
		c.writeTokenFile(token)
	}

	return c, nil
}

// reconcileStableSessions marks persisted reverse/bind sessions offline on
// boot: their live TCP connections only exist in the tunnel manager of the
// process that accepted or dialed them, so after a restart the old connId is
// stale. Leaving state=online would let the UI send keys into a dead lookup.
func (c *Core) reconcileStableSessions() {
	now := time.Now().UnixMilli()
	for _, raw := range c.store.List(store.ColSessions) {
		var s model.Session
		if json.Unmarshal(raw, &s) != nil {
			continue
		}
		if s.Kind != "reverse" && s.Kind != "bind" {
			continue
		}
		if s.State == "offline" {
			continue
		}
		s.State = "offline"
		s.UpdatedAt = now
		_ = c.putSession(s)
	}
}

func storeIsEmpty(st *store.Store) bool {
	return st.Len(store.ColSessions) == 0 && st.Len(store.ColTunnels) == 0 && st.Len(store.ColServices) == 0
}

// Start starts the desktop RAW listener when enabled. Headless mode serves
// /raw from the shared headless mux, so Start is a no-op there.
func (c *Core) Start() error {
	if c.mode == "headless" {
		return nil
	}
	s := c.GetSettings()
	if !s.RawEnabled {
		return nil
	}
	c.rawMu.Lock()
	token := c.rawToken
	if token == "" {
		token = randomHex(16)
		c.rawToken = token
	}
	c.rawEnabled = true
	c.rawMu.Unlock()

	addr := s.RawAddr
	if addr == "" {
		addr = "127.0.0.1:9222"
	}
	if err := c.startRawServerWithFallback(addr); err != nil {
		c.rawMu.Lock()
		if !c.rawRunning {
			c.rawEnabled = false
			c.rawToken = ""
		}
		c.rawMu.Unlock()
		c.writeTokenFile("")
		return err
	}
	c.writeTokenFile(token)
	return nil
}

// Shutdown stops listeners, tunnels, plugins and flushes the store/audit log.
// It is safe to call multiple times.
func (c *Core) Shutdown() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.mu.Unlock()

	c.stopRawServer()
	c.rawMu.Lock()
	c.rawEnabled = false
	c.rawToken = ""
	c.rawMu.Unlock()
	c.writeTokenFile("")

	c.closeAllHTTPStableConns()
	if c.tunnels != nil {
		c.tunnels.StopAll()
	}
	if c.plugins != nil {
		_ = c.plugins.Close()
	}
	if c.audit != nil {
		_ = c.audit.Close()
	}
	if c.store != nil {
		_ = c.store.Close()
	}
}

// SetEmitter installs the event sink. A nil emitter discards events.
func (c *Core) SetEmitter(fn func(model.Event)) {
	c.mu.Lock()
	c.emitter = fn
	c.mu.Unlock()
}

// emit allocates a monotonically increasing sequence number and synchronously
// delivers the event, recovering from any panic in the emitter.
func (c *Core) emit(kind, action, text string, ok bool, data map[string]any) model.Event {
	c.mu.Lock()
	c.seq++
	seq := c.seq
	fn := c.emitter
	c.mu.Unlock()

	evt := model.Event{
		Seq:    seq,
		TS:     time.Now().UnixMilli(),
		Kind:   kind,
		Action: action,
		Text:   audit.Sanitize(text),
		OK:     ok,
		Data:   data,
	}
	if fn != nil {
		func() {
			defer func() { _ = recover() }()
			fn(evt)
		}()
	}
	return evt
}

// auditEvent appends one row to the audit trail; failures are swallowed so
// that audit I/O never breaks the business operation.
func (c *Core) auditEvent(actor, action, session, summary string, ok bool, intent *model.Intent) model.TimelineEvent {
	if c.audit == nil {
		return model.TimelineEvent{}
	}
	ev, err := c.audit.Append(model.TimelineEvent{
		Actor:   actor,
		Action:  action,
		Session: session,
		Summary: summary,
		OK:      ok,
		Intent:  intent,
		TS:      time.Now().UnixMilli(),
	})
	if err != nil {
		return model.TimelineEvent{}
	}
	return ev
}

// Bootstrap returns the startup snapshot consumed by the frontend.
func (c *Core) Bootstrap() model.Bootstrap {
	return model.Bootstrap{
		Version:  c.version,
		DataDir:  c.dataDir,
		Mode:     c.mode,
		Settings: c.GetSettings(),
		Raw:      c.GetRawInfo(),
	}
}

// GetSettings reads the persisted settings, falling back to defaults.
func (c *Core) GetSettings() model.Settings {
	def := model.DefaultSettings()
	if raw, ok := c.store.Get(store.ColSettings, "default"); ok {
		s := def
		if err := json.Unmarshal(raw, &s); err == nil {
			if s.Theme == "" {
				s.Theme = def.Theme
			}
			if s.AIMode == "" {
				s.AIMode = def.AIMode
			}
			if strings.TrimSpace(s.RawAddr) == "" {
				s.RawAddr = def.RawAddr
			}
			if s.TerminalFontSize == 0 {
				s.TerminalFontSize = def.TerminalFontSize
			}
			s.ExtPanel = normalizeExtPanel(s.ExtPanel)
			return s
		}
	}
	return def
}

// normalizeExtPanel keeps known module IDs once, appends missing modules in
// default order and fills missing visibility flags from defaults.
func normalizeExtPanel(cfg model.ExtPanelConfig) model.ExtPanelConfig {
	def := model.DefaultExtPanelConfig()
	ids := model.ExtPanelModuleIDs()
	known := make(map[string]bool, len(ids))
	for _, id := range ids {
		known[id] = true
	}
	out := model.ExtPanelConfig{Order: make([]string, 0, len(ids)), Enabled: make(map[string]bool, len(ids))}
	seen := make(map[string]bool, len(ids))
	for _, id := range cfg.Order {
		id = strings.TrimSpace(id)
		if known[id] && !seen[id] {
			out.Order = append(out.Order, id)
			seen[id] = true
		}
	}
	for _, id := range ids {
		if !seen[id] {
			out.Order = append(out.Order, id)
		}
	}
	for _, id := range ids {
		if v, ok := cfg.Enabled[id]; ok {
			out.Enabled[id] = v
		} else {
			out.Enabled[id] = def.Enabled[id]
		}
	}
	return out
}

// SaveSettings validates and persists user preferences. RawEnabled is owned by
// SetRawEnabled and is preserved regardless of the incoming value.
func (c *Core) SaveSettings(s model.Settings) error {
	if s.Theme != "light" && s.Theme != "dark" {
		return errors.New("theme must be light or dark")
	}
	if s.AIMode != "visible" && s.AIMode != "silent" {
		return errors.New("aiMode must be visible or silent")
	}
	s.RawAddr = strings.TrimSpace(s.RawAddr)
	if s.RawAddr == "" {
		s.RawAddr = "127.0.0.1:9222"
	}
	if s.TerminalFontSize < 12 {
		s.TerminalFontSize = 12
	}
	if s.TerminalFontSize > 18 {
		s.TerminalFontSize = 18
	}
	s.ExtPanel = normalizeExtPanel(s.ExtPanel)
	c.rawMu.Lock()
	s.RawEnabled = c.rawEnabled
	c.rawMu.Unlock()

	if err := c.store.Put(store.ColSettings, "default", s); err != nil {
		return err
	}
	c.emit("settings", "save", "设置已保存", true, map[string]any{
		"theme":  s.Theme,
		"aiMode": s.AIMode,
	})
	return nil
}

// persistRawEnabled updates only the RawEnabled flag of the stored settings.
func (c *Core) persistRawEnabled(enabled bool) {
	s := c.GetSettings()
	s.RawEnabled = enabled
	_ = c.store.Put(store.ColSettings, "default", s)
}

// GetRawInfo returns the current takeover endpoint description.
func (c *Core) GetRawInfo() model.RawInfo {
	s := c.GetSettings()
	c.rawMu.Lock()
	enabled := c.rawEnabled && c.rawToken != ""
	token := c.rawToken
	c.rawMu.Unlock()
	addr := s.RawAddr
	c.rawMu.Lock()
	if c.mode == "headless" {
		if c.headlessRawAddr != "" {
			addr = c.headlessRawAddr
		}
	} else if c.rawRunning && c.desktopRawAddr != "" {
		// Port-conflict fallback may have moved the desktop listener; always
		// advertise the port that is actually bound.
		addr = c.desktopRawAddr
	}
	c.rawMu.Unlock()
	if addr == "" {
		addr = "127.0.0.1:9222"
	}
	return model.RawInfo{
		Enabled:  enabled,
		Endpoint: "http://" + addr,
		Token:    token,
		Mode:     s.AIMode,
	}
}

// SetRawEnabled turns AI takeover on (rotating the token) or off (revoking the
// token and stopping the desktop listener).
func (c *Core) SetRawEnabled(enabled bool) (model.RawInfo, error) {
	if !enabled {
		c.rawMu.Lock()
		c.rawEnabled = false
		c.rawToken = ""
		c.rawMu.Unlock()
		c.stopRawServer()
		c.writeTokenFile("")
		c.persistRawEnabled(false)
		return c.GetRawInfo(), nil
	}

	s := c.GetSettings()
	token := randomHex(16)
	c.rawMu.Lock()
	c.rawEnabled = true
	c.rawToken = token
	c.rawMu.Unlock()

	if c.mode == "desktop" {
		addr := s.RawAddr
		if addr == "" {
			addr = "127.0.0.1:9222"
		}
		if err := c.startRawServerWithFallback(addr); err != nil {
			c.rawMu.Lock()
			c.rawEnabled = false
			c.rawToken = ""
			c.rawMu.Unlock()
			c.writeTokenFile("")
			c.persistRawEnabled(false)
			return c.GetRawInfo(), err
		}
	}
	c.writeTokenFile(token)
	c.persistRawEnabled(true)
	return c.GetRawInfo(), nil
}

// rawListenAddr enforces the loopback-only rule for the RAW listener: a
// non-loopback host is folded to 127.0.0.1 and invalid host names are rejected.
func rawListenAddr(addr string) (string, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		addr = "127.0.0.1:9222"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("invalid raw address %q: %w", addr, err)
	}
	if host == "" || strings.EqualFold(host, "localhost") {
		host = "127.0.0.1"
	}
	if ip := net.ParseIP(host); ip != nil {
		if !ip.IsLoopback() {
			host = "127.0.0.1"
		}
	} else {
		return "", fmt.Errorf("raw address %q must use a loopback host", addr)
	}
	return net.JoinHostPort(host, port), nil
}

// startRawServer binds the desktop RAW listener. It is a no-op if already
// running, and returns the bind error without touching global state on failure.
func (c *Core) startRawServer(addr string) error {
	c.rawMu.Lock()
	defer c.rawMu.Unlock()
	if c.rawRunning {
		return nil
	}
	bindAddr, err := rawListenAddr(addr)
	if err != nil {
		return fmt.Errorf("raw listen %s: %w", addr, err)
	}
	ln, err := net.Listen("tcp", bindAddr)
	if err != nil {
		return fmt.Errorf("raw listen %s: %w", addr, err)
	}
	srv := &http.Server{
		Addr:              bindAddr,
		Handler:           c.RawHandler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	c.rawLn = ln
	c.rawServer = srv
	c.rawRunning = true
	c.desktopRawAddr = ln.Addr().String()
	go func() {
		_ = srv.Serve(ln)
	}()
	return nil
}

// startRawServerWithFallback binds the preferred loopback address; if that
// port is already taken (for example by a headless preview or another tool)
// it walks the next 20 ports and finally asks the OS for an ephemeral port.
func (c *Core) startRawServerWithFallback(addr string) error {
	firstErr := c.startRawServer(addr)
	if firstErr == nil {
		return nil
	}
	bindAddr, err := rawListenAddr(addr)
	if err != nil {
		// Invalid configuration (non-loopback host etc.) must not silently move.
		return firstErr
	}
	host, portStr, err := net.SplitHostPort(bindAddr)
	if err != nil {
		return firstErr
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return firstErr
	}
	for i := 1; i <= 20; i++ {
		cand := net.JoinHostPort(host, strconv.Itoa(port+i))
		if err := c.startRawServer(cand); err == nil {
			return nil
		}
	}
	if err := c.startRawServer(net.JoinHostPort(host, "0")); err == nil {
		return nil
	}
	return firstErr
}

func (c *Core) stopRawServer() {
	c.rawMu.Lock()
	srv := c.rawServer
	ln := c.rawLn
	c.rawServer = nil
	c.rawLn = nil
	c.rawRunning = false
	c.desktopRawAddr = ""
	c.rawMu.Unlock()

	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = srv.Shutdown(ctx)
		cancel()
	}
	if ln != nil {
		_ = ln.Close()
	}
}

func (c *Core) tokenFilePath() string {
	return filepath.Join(c.dataDir, "run", "raw_token.txt")
}

func (c *Core) writeTokenFile(token string) {
	p := c.tokenFilePath()
	if token == "" {
		_ = os.Remove(p)
		return
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(token+"\n"), 0o600); err == nil {
		_ = os.Chmod(p, 0o600)
	}
}

// newID generates a collision-free short identifier such as s-a1b2c3.
func (c *Core) newID(prefix, collection string) string {
	for i := 0; i < 32; i++ {
		id := prefix + randomHex(3)
		if _, exists := c.store.Get(collection, id); !exists {
			return id
		}
	}
	return prefix + randomHex(6)
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand should never fail on supported platforms; degrade
		// gracefully instead of panicking.
		now := time.Now().UnixNano()
		for i := range b {
			b[i] = byte(now >> (uint(i%8) * 8))
		}
	}
	return hex.EncodeToString(b)
}

// newPayloadClient builds the per-session HTTP client (honoring Session.Proxy)
// and payload adapter with the given timeout.
func (c *Core) newPayloadClient(sess model.Session, timeout time.Duration) (*payload.Client, context.Context, context.CancelFunc, error) {
	hc, err := transport.NewHTTPClient(sess.Proxy, timeout)
	if err != nil {
		return nil, nil, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	client, err := payload.NewClient(sess, payload.Options{
		HTTPClient: hc,
		Timeout:    timeout,
	})
	if err != nil {
		cancel()
		return nil, nil, nil, err
	}
	return client, ctx, cancel, nil
}

func encodeForPayload(payloadName string) string {
	switch strings.ToLower(strings.TrimSpace(payloadName)) {
	case "mini_base64":
		return "base64"
	case "mini_obf":
		return "obf"
	default:
		return "raw"
	}
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}
