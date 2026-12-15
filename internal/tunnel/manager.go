// Package tunnel owns runtime SOCKS5 / port-forward / reverse-listener
// transports. It manages live listeners, accepted reverse-shell connections
// and the event notifications consumed by the core engine.
package tunnel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"logos/internal/model"
)

// Notify pushes asynchronous runtime events to the core event bus.
// Kinds used: "reverse" (connected/disconnected), "terminal" (output), "tunnel".
type Notify func(kind, action, text string, ok bool, data map[string]any)

// liveTunnel is the runtime state of one started tunnel.
type liveTunnel struct {
	id         string
	kind       string
	tunnel     model.Tunnel
	ln         net.Listener
	listenAddr string
	ctx        context.Context
	cancel     context.CancelFunc
	wg         sync.WaitGroup

	// The fields below are guarded by Manager.mu.
	closed  bool
	state   string
	lastErr string
	active  int
	conns   map[net.Conn]struct{}
	reverse map[string]*reverseConn
}

// reverseConn is one accepted reverse-shell connection of a listen tunnel.
type reverseConn struct {
	id       string
	tunnelID string
	conn     net.Conn
	writeMu  sync.Mutex
	closed   atomic.Bool
	once     sync.Once
}

func (rc *reverseConn) close() {
	rc.once.Do(func() {
		rc.closed.Store(true)
		_ = rc.conn.Close()
	})
}

func (rc *reverseConn) write(b []byte) error {
	rc.writeMu.Lock()
	defer rc.writeMu.Unlock()
	if rc.closed.Load() {
		return net.ErrClosed
	}
	_ = rc.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := rc.conn.Write(b)
	_ = rc.conn.SetWriteDeadline(time.Time{})
	if err != nil {
		return err
	}
	return nil
}

// Manager owns live tunnel listeners and accepted reverse connections.
// All exported methods are safe for concurrent use.
type Manager struct {
	mu      sync.Mutex
	notify  Notify
	lives   map[string]*liveTunnel
	conns   map[string]*reverseConn
	frameFn func(connID, id string, payload []byte)
	seq     int64
}

// NewManager creates an empty tunnel manager.
func NewManager(notify Notify) *Manager {
	return &Manager{
		notify: notify,
		lives:  make(map[string]*liveTunnel),
		conns:  make(map[string]*reverseConn),
	}
}

// SetNotify updates the event callback.
func (m *Manager) SetNotify(notify Notify) {
	m.mu.Lock()
	m.notify = notify
	m.mu.Unlock()
}

// SetStableFrameHandler registers the callback for in-band file response
// frames received from stable-shell agents.
func (m *Manager) SetStableFrameHandler(fn func(connID, id string, payload []byte)) {
	m.mu.Lock()
	m.frameFn = fn
	m.mu.Unlock()
}

func (m *Manager) dispatchStableFrame(connID, id string, payload []byte) {
	m.mu.Lock()
	fn := m.frameFn
	m.mu.Unlock()
	if fn != nil {
		fn(connID, id, payload)
	}
}

// emit invokes the current notify callback without holding any lock.
func (m *Manager) emit(kind, action, text string, ok bool, data map[string]any) {
	m.mu.Lock()
	n := m.notify
	m.mu.Unlock()
	if n != nil {
		n(kind, action, text, ok, data)
	}
}

// Start binds/starts the runtime for a tunnel definition.
func (m *Manager) Start(t model.Tunnel) (model.Tunnel, error) {
	t.ID = strings.TrimSpace(t.ID)
	t.Kind = strings.ToLower(strings.TrimSpace(t.Kind))
	t.ListenAddr = strings.TrimSpace(t.ListenAddr)
	t.TargetAddr = strings.TrimSpace(t.TargetAddr)
	t.Upstream = strings.TrimSpace(t.Upstream)
	if t.ID == "" {
		return t, errors.New("tunnel: id is required")
	}
	// Re-starting the same ID replaces the previous runtime.
	m.Stop(t.ID)

	fail := func(err error) (model.Tunnel, error) {
		t.State = "error"
		t.Error = err.Error()
		t.Connections = 0
		m.mu.Lock()
		m.lives[t.ID] = &liveTunnel{
			id:      t.ID,
			kind:    t.Kind,
			tunnel:  t,
			state:   "error",
			lastErr: err.Error(),
			conns:   make(map[net.Conn]struct{}),
			reverse: make(map[string]*reverseConn),
		}
		m.mu.Unlock()
		return t, err
	}

	switch t.Kind {
	case "socks5":
		if t.ListenAddr == "" {
			t.ListenAddr = "127.0.0.1:1080"
		}
	case "listen":
		if t.ListenAddr == "" {
			t.ListenAddr = "0.0.0.0:4455"
		}
	case "forward":
		if t.ListenAddr == "" {
			t.ListenAddr = "127.0.0.1:13306"
		}
		if t.TargetAddr == "" {
			return fail(errors.New("tunnel: forward requires targetAddr"))
		}
	default:
		return fail(fmt.Errorf("tunnel: unsupported kind %q", t.Kind))
	}
	if err := validateUpstream(t.Upstream); err != nil {
		return fail(err)
	}

	ln, err := net.Listen("tcp", t.ListenAddr)
	if err != nil {
		return fail(fmt.Errorf("tunnel: listen %s: %w", t.ListenAddr, err))
	}
	actual := ln.Addr().String()
	t.ListenAddr = actual
	t.State = "running"
	t.Connections = 0
	t.Error = ""

	ctx, cancel := context.WithCancel(context.Background())
	live := &liveTunnel{
		id:         t.ID,
		kind:       t.Kind,
		tunnel:     t,
		ln:         ln,
		listenAddr: actual,
		ctx:        ctx,
		cancel:     cancel,
		state:      "running",
		conns:      make(map[net.Conn]struct{}),
		reverse:    make(map[string]*reverseConn),
	}
	m.mu.Lock()
	m.lives[t.ID] = live
	live.wg.Add(1)
	m.mu.Unlock()

	switch t.Kind {
	case "socks5", "forward":
		go m.acceptProxy(live)
	case "listen":
		go m.acceptListen(live)
	}
	return t, nil
}

// Stop stops a running tunnel and closes its listener / connections. Idempotent.
func (m *Manager) Stop(id string) {
	m.mu.Lock()
	live, ok := m.lives[id]
	if !ok || live == nil {
		m.mu.Unlock()
		return
	}
	delete(m.lives, id)
	live.closed = true
	live.state = "stopped"
	ln := live.ln
	conns := make([]net.Conn, 0, len(live.conns))
	for c := range live.conns {
		conns = append(conns, c)
	}
	revs := make([]*reverseConn, 0, len(live.reverse))
	for _, rc := range live.reverse {
		revs = append(revs, rc)
	}
	m.mu.Unlock()

	if live.cancel != nil {
		live.cancel()
	}
	if ln != nil {
		_ = ln.Close()
	}
	for _, c := range conns {
		_ = c.Close()
	}
	for _, rc := range revs {
		rc.close()
	}
	live.wg.Wait()
}

// Status returns the live state, connection count and last error for a tunnel.
func (m *Manager) Status(id string) (state string, connections int, lastErr string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	live, ok := m.lives[id]
	if !ok || live == nil {
		return "stopped", 0, ""
	}
	st := live.state
	if st == "" {
		st = "stopped"
	}
	return st, live.active, live.lastErr
}

// WriteConn writes data to an accepted reverse-shell connection.
func (m *Manager) WriteConn(connID, data string) error {
	m.mu.Lock()
	rc := m.conns[connID]
	m.mu.Unlock()
	if rc == nil {
		return fmt.Errorf("tunnel: connection %q not found", connID)
	}
	if rc.closed.Load() {
		return fmt.Errorf("tunnel: connection %q is closed", connID)
	}
	if err := rc.write([]byte(data)); err != nil {
		if rc.closed.Load() {
			return fmt.Errorf("tunnel: connection %q is closed", connID)
		}
		return fmt.Errorf("tunnel: write connection %q: %w", connID, err)
	}
	return nil
}

// CloseConn closes an accepted reverse-shell connection.
func (m *Manager) CloseConn(connID string) error {
	m.mu.Lock()
	rc := m.conns[connID]
	m.mu.Unlock()
	if rc == nil {
		return fmt.Errorf("tunnel: connection %q not found", connID)
	}
	rc.close()
	return nil
}

// verifyStableHandshake reads the first line the bind-shell agent sends and
// compares it with the per-deployment token. Dialing a plain web port (for
// example a container-mapped HTTP service) would otherwise look "connected"
// and feed shell bytes into Apache/nginx.
func verifyStableHandshake(c net.Conn, timeout time.Duration, token string) error {
	_ = c.SetReadDeadline(time.Now().Add(timeout))
	buf := make([]byte, 0, 96)
	one := make([]byte, 1)
	for len(buf) < 128 {
		n, err := c.Read(one)
		if n > 0 {
			buf = append(buf, one[0])
			if one[0] == '\n' {
				break
			}
		}
		if err != nil {
			if len(buf) == 0 {
				return fmt.Errorf("未返回稳定 Shell 握手（可能不是代理端口）: %w", err)
			}
			break
		}
	}
	_ = c.SetReadDeadline(time.Time{})
	got := strings.TrimRight(string(buf), "\r\n")
	want := "LGS_STABLE:" + token
	if got != want {
		snippet := strings.TrimSpace(got)
		if snippet == "" {
			snippet = "无响应"
		}
		return fmt.Errorf("端口不是 Logos 稳定 Shell 代理（握手不匹配：%s），可能连到了 Web 服务或其他端口", truncatePlain(snippet, 60))
	}
	return nil
}

func truncatePlain(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// DialConn dials a stable bind-shell endpoint on the target, verifies the
// agent handshake when handshake is non-empty, registers the connection so
// WriteConn/CloseConn can drive it, and starts forwarding output events to the
// core. It returns the managed connection ID.
func (m *Manager) DialConn(target string, timeout time.Duration, handshake string) (string, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return "", errors.New("tunnel: empty dial target")
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	c, err := net.DialTimeout("tcp", target, timeout)
	if err != nil {
		return "", fmt.Errorf("tunnel: dial %s: %w", target, err)
	}
	if handshake != "" {
		if herr := verifyStableHandshake(c, timeout, handshake); herr != nil {
			_ = c.Close()
			return "", fmt.Errorf("tunnel: %s %w", target, herr)
		}
	}
	m.mu.Lock()
	m.seq++
	cid := fmt.Sprintf("d%d", m.seq)
	rc := &reverseConn{id: cid, conn: c}
	m.conns[cid] = rc
	notify := m.notify
	m.mu.Unlock()
	if notify != nil {
		notify("bind", "connected", target, true, map[string]any{
			"connID":    cid,
			"remote":    target,
			"shellType": "bind",
		})
	}
	go m.readDialed(rc, cid, target)
	return cid, nil
}

func (m *Manager) readDialed(rc *reverseConn, cid, target string) {
	defer func() {
		rc.close()
		m.mu.Lock()
		delete(m.conns, cid)
		m.mu.Unlock()
		m.emit("bind", "disconnected", target, false, map[string]any{
			"connID": cid,
			"remote": target,
		})
	}()
	buf := make([]byte, 4096)
	filter := NewStableOutputFilter(cid, m.dispatchStableFrame)
	for {
		n, err := rc.conn.Read(buf)
		if n > 0 {
			if out := filter.Feed(buf[:n]); len(out) > 0 {
				m.emit("terminal", "output", "", true, map[string]any{
					"connID": cid,
					"output": string(out),
				})
			}
		}
		if err != nil {
			break
		}
	}
}

// StopAll stops every live tunnel and closes any directly dialed connections.
func (m *Manager) StopAll() {
	m.mu.Lock()
	ids := make([]string, 0, len(m.lives))
	for id := range m.lives {
		ids = append(ids, id)
	}
	conns := make([]*reverseConn, 0, len(m.conns))
	for _, rc := range m.conns {
		conns = append(conns, rc)
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.Stop(id)
	}
	for _, rc := range conns {
		rc.close()
	}
}

func (m *Manager) isClosed(live *liveTunnel) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return live.closed
}

func (m *Manager) setLastErr(live *liveTunnel, err error) {
	if err == nil {
		return
	}
	m.mu.Lock()
	live.lastErr = err.Error()
	m.mu.Unlock()
}

// registerConn tracks a client connection and increments the active count.
func (m *Manager) registerConn(live *liveTunnel, c net.Conn) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if live.closed {
		return false
	}
	live.conns[c] = struct{}{}
	live.active++
	return true
}

func (m *Manager) unregisterConn(live *liveTunnel, c net.Conn) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(live.conns, c)
	if live.active > 0 {
		live.active--
	}
}

// trackConn tracks an auxiliary socket (dialed remote) so Stop can close it.
func (m *Manager) trackConn(live *liveTunnel, c net.Conn) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if live.closed {
		return false
	}
	live.conns[c] = struct{}{}
	return true
}

func (m *Manager) untrackConn(live *liveTunnel, c net.Conn) {
	m.mu.Lock()
	delete(live.conns, c)
	m.mu.Unlock()
}

// acceptProxy runs the accept loop for socks5 and forward tunnels.
func (m *Manager) acceptProxy(live *liveTunnel) {
	defer live.wg.Done()
	for {
		c, err := live.ln.Accept()
		if err != nil {
			if m.isClosed(live) {
				return
			}
			m.setLastErr(live, err)
			return
		}
		if !m.registerConn(live, c) {
			_ = c.Close()
			continue
		}
		live.wg.Add(1)
		go func(c net.Conn) {
			defer live.wg.Done()
			defer func() {
				m.unregisterConn(live, c)
				_ = c.Close()
			}()
			var herr error
			switch live.kind {
			case "socks5":
				herr = m.handleSOCKS5(live, c)
			case "forward":
				herr = m.handleForward(live, c)
			}
			if herr != nil && !isNormalErr(herr) {
				m.setLastErr(live, herr)
			}
		}(c)
	}
}

func isNormalErr(err error) bool {
	if err == nil {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) || errors.Is(err, context.Canceled) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, s := range []string{
		"use of closed network connection",
		"forcibly closed",
		"connection was aborted",
		"broken pipe",
		"connection reset",
		"wsarecv",
		"wsasend",
	} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}
