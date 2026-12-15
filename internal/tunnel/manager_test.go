package tunnel

import (
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/proxy"

	"logos/internal/model"
)

// ---- test helpers -----------------------------------------------------------

type event struct {
	kind   string
	action string
	text   string
	ok     bool
	data   map[string]any
}

type recorder struct {
	mu     sync.Mutex
	events []event
	ch     chan event
}

func newRecorder() *recorder {
	return &recorder{ch: make(chan event, 128)}
}

func (r *recorder) notify(kind, action, text string, ok bool, data map[string]any) {
	e := event{kind: kind, action: action, text: text, ok: ok, data: data}
	r.mu.Lock()
	r.events = append(r.events, e)
	r.mu.Unlock()
	select {
	case r.ch <- e:
	default:
	}
}

func (r *recorder) wait(t *testing.T, timeout time.Duration, match func(event) bool) event {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case e := <-r.ch:
			if match(e) {
				return e
			}
		case <-deadline:
			r.mu.Lock()
			all := append([]event(nil), r.events...)
			r.mu.Unlock()
			t.Fatalf("timed out waiting for event; recorded=%v", all)
			return event{}
		}
	}
}

type echoServer struct {
	ln    net.Listener
	mu    sync.Mutex
	conns map[net.Conn]struct{}
}

func startEcho(t *testing.T) *echoServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("echo listen: %v", err)
	}
	s := &echoServer{ln: ln, conns: make(map[net.Conn]struct{})}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns[c] = struct{}{}
			s.mu.Unlock()
			go func(c net.Conn) {
				defer func() {
					_ = c.Close()
					s.mu.Lock()
					delete(s.conns, c)
					s.mu.Unlock()
				}()
				_, _ = io.Copy(c, c)
			}(c)
		}
	}()
	t.Cleanup(s.Close)
	return s
}

func (s *echoServer) Addr() string { return s.ln.Addr().String() }

func (s *echoServer) Close() {
	_ = s.ln.Close()
	s.mu.Lock()
	for c := range s.conns {
		_ = c.Close()
	}
	s.mu.Unlock()
}

func readN(t *testing.T, c net.Conn, n int, timeout time.Duration) string {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(timeout))
	defer c.SetReadDeadline(time.Time{})
	buf := make([]byte, n)
	if _, err := io.ReadFull(c, buf); err != nil {
		t.Fatalf("read %d bytes: %v", n, err)
	}
	return string(buf)
}

func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func reserveFreeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve addr: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

// rawSOCKS5Connect performs a hand-built SOCKS5 handshake so tests can pick
// the address type (IPv4, domain, IPv6) explicitly.
func rawSOCKS5Connect(t *testing.T, proxyAddr string, atyp byte, host string, port int) net.Conn {
	t.Helper()
	c, err := net.DialTimeout("tcp", proxyAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial socks5: %v", err)
	}
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		t.Fatalf("greeting write: %v", err)
	}
	resp := make([]byte, 2)
	if _, err := io.ReadFull(c, resp); err != nil {
		t.Fatalf("greeting reply: %v", err)
	}
	if resp[0] != 0x05 || resp[1] != 0x00 {
		t.Fatalf("greeting reply = %v, want 05 00", resp)
	}
	req := []byte{0x05, 0x01, 0x00, atyp}
	switch atyp {
	case 0x01:
		ip := net.ParseIP(host).To4()
		if ip == nil {
			t.Fatalf("bad ipv4 %q", host)
		}
		req = append(req, ip...)
	case 0x04:
		ip := net.ParseIP(host).To16()
		if ip == nil {
			t.Fatalf("bad ipv6 %q", host)
		}
		req = append(req, ip...)
	case 0x03:
		req = append(req, byte(len(host)))
		req = append(req, host...)
	}
	req = append(req, byte(port>>8), byte(port))
	if _, err := c.Write(req); err != nil {
		t.Fatalf("connect write: %v", err)
	}
	rep := make([]byte, 10)
	if _, err := io.ReadFull(c, rep); err != nil {
		t.Fatalf("connect reply: %v", err)
	}
	want := []byte{0x05, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}
	for i := range want {
		if rep[i] != want[i] {
			t.Fatalf("connect reply = % v, want % v", rep, want)
		}
	}
	_ = c.SetDeadline(time.Time{})
	return c
}

// ---- SOCKS5 -----------------------------------------------------------------

func TestSOCKS5Basic(t *testing.T) {
	echo := startEcho(t)
	rec := newRecorder()
	m := NewManager(rec.notify)
	defer m.StopAll()

	got, err := m.Start(model.Tunnel{ID: "t-socks", Kind: "socks5", ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if got.State != "running" {
		t.Fatalf("state = %q, want running", got.State)
	}
	if got.ListenAddr == "127.0.0.1:0" || !strings.HasPrefix(got.ListenAddr, "127.0.0.1:") {
		t.Fatalf("ListenAddr not resolved: %q", got.ListenAddr)
	}
	if got.ID != "t-socks" || got.Kind != "socks5" {
		t.Fatalf("unexpected tunnel returned: %+v", got)
	}

	dialer, err := proxy.SOCKS5("tcp", got.ListenAddr, nil, proxy.Direct)
	if err != nil {
		t.Fatalf("proxy.SOCKS5: %v", err)
	}
	c, err := dialer.Dial("tcp", echo.Addr())
	if err != nil {
		t.Fatalf("dial via socks5: %v", err)
	}
	defer c.Close()

	payload := "hello over socks5"
	if _, err := c.Write([]byte(payload)); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got := readN(t, c, len(payload), 2*time.Second); got != payload {
		t.Fatalf("echo = %q, want %q", got, payload)
	}

	if st, conns, _ := m.Status("t-socks"); st != "running" || conns != 1 {
		t.Fatalf("status = (%q, %d), want (running, 1)", st, conns)
	}
	_ = c.Close()
	waitFor(t, 2*time.Second, "connections to drop to 0", func() bool {
		st, conns, _ := m.Status("t-socks")
		return st == "running" && conns == 0
	})

	m.Stop("t-socks")
	if st, conns, _ := m.Status("t-socks"); st != "stopped" || conns != 0 {
		t.Fatalf("after Stop status = (%q, %d), want (stopped, 0)", st, conns)
	}
}

func TestSOCKS5AddressTypes(t *testing.T) {
	echo := startEcho(t)
	m := NewManager(nil)
	defer m.StopAll()
	got, err := m.Start(model.Tunnel{ID: "t-atyp", Kind: "socks5", ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	_, portStr, _ := net.SplitHostPort(echo.Addr())
	var port int
	fmt.Sscanf(portStr, "%d", &port)

	t.Run("ipv4", func(t *testing.T) {
		c := rawSOCKS5Connect(t, got.ListenAddr, 0x01, "127.0.0.1", port)
		defer c.Close()
		if _, err := c.Write([]byte("v4")); err != nil {
			t.Fatal(err)
		}
		if s := readN(t, c, 2, 2*time.Second); s != "v4" {
			t.Fatalf("echo = %q", s)
		}
	})

	t.Run("domain", func(t *testing.T) {
		// Use the dotted literal as a domain name to exercise ATYP=0x03
		// without depending on localhost DNS resolution order.
		c := rawSOCKS5Connect(t, got.ListenAddr, 0x03, "127.0.0.1", port)
		defer c.Close()
		if _, err := c.Write([]byte("dom")); err != nil {
			t.Fatal(err)
		}
		if s := readN(t, c, 3, 2*time.Second); s != "dom" {
			t.Fatalf("echo = %q", s)
		}
	})

	t.Run("ipv6", func(t *testing.T) {
		ln6, err := net.Listen("tcp", "[::1]:0")
		if err != nil {
			t.Skipf("IPv6 loopback unavailable: %v", err)
		}
		defer ln6.Close()
		go func() {
			for {
				c, err := ln6.Accept()
				if err != nil {
					return
				}
				go func(c net.Conn) {
					defer c.Close()
					io.Copy(c, c)
				}(c)
			}
		}()
		_, p6, _ := net.SplitHostPort(ln6.Addr().String())
		var port6 int
		fmt.Sscanf(p6, "%d", &port6)
		c := rawSOCKS5Connect(t, got.ListenAddr, 0x04, "::1", port6)
		defer c.Close()
		if _, err := c.Write([]byte("v6")); err != nil {
			t.Fatal(err)
		}
		if s := readN(t, c, 2, 2*time.Second); s != "v6" {
			t.Fatalf("echo = %q", s)
		}
	})
}

func TestSOCKS5UpstreamAndForward(t *testing.T) {
	echo := startEcho(t)
	m := NewManager(nil)
	defer m.StopAll()

	up, err := m.Start(model.Tunnel{ID: "up", Kind: "socks5", ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("start upstream: %v", err)
	}
	front, err := m.Start(model.Tunnel{
		ID: "front", Kind: "socks5", ListenAddr: "127.0.0.1:0",
		Upstream: "socks5://" + up.ListenAddr,
	})
	if err != nil {
		t.Fatalf("start front: %v", err)
	}
	dialer, err := proxy.SOCKS5("tcp", front.ListenAddr, nil, proxy.Direct)
	if err != nil {
		t.Fatalf("proxy.SOCKS5: %v", err)
	}
	c, err := dialer.Dial("tcp", echo.Addr())
	if err != nil {
		t.Fatalf("dial through chained socks5: %v", err)
	}
	if _, err := c.Write([]byte("chained")); err != nil {
		t.Fatal(err)
	}
	if s := readN(t, c, len("chained"), 3*time.Second); s != "chained" {
		t.Fatalf("echo = %q", s)
	}
	_ = c.Close()

	// Forward tunnel that dials its target through the upstream SOCKS5 tunnel.
	fwd, err := m.Start(model.Tunnel{
		ID: "fwd-up", Kind: "forward", ListenAddr: "127.0.0.1:0",
		TargetAddr: echo.Addr(), Upstream: "socks5://" + up.ListenAddr,
	})
	if err != nil {
		t.Fatalf("start forward via upstream: %v", err)
	}
	fc, err := net.DialTimeout("tcp", fwd.ListenAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial forward: %v", err)
	}
	if _, err := fc.Write([]byte("fwd-via-proxy")); err != nil {
		t.Fatal(err)
	}
	if s := readN(t, fc, len("fwd-via-proxy"), 3*time.Second); s != "fwd-via-proxy" {
		t.Fatalf("echo = %q", s)
	}
	_ = fc.Close()
}

func TestStartInvalidAndBadUpstream(t *testing.T) {
	m := NewManager(nil)
	defer m.StopAll()

	if _, err := m.Start(model.Tunnel{ID: "", Kind: "socks5"}); err == nil {
		t.Fatal("expected error for empty id")
	}
	if _, err := m.Start(model.Tunnel{ID: "bad-kind", Kind: "nope"}); err == nil {
		t.Fatal("expected error for unsupported kind")
	}
	if _, err := m.Start(model.Tunnel{ID: "bad-fwd", Kind: "forward", ListenAddr: "127.0.0.1:0"}); err == nil {
		t.Fatal("expected error for forward without targetAddr")
	}
	got, err := m.Start(model.Tunnel{ID: "bad-up", Kind: "socks5", ListenAddr: "127.0.0.1:0", Upstream: "http://127.0.0.1:1"})
	if err == nil {
		t.Fatal("expected error for invalid upstream scheme")
	}
	if got.State != "error" || got.Error == "" {
		t.Fatalf("returned tunnel = %+v, want state error with message", got)
	}
	if st, _, lastErr := m.Status("bad-up"); st != "error" || lastErr == "" {
		t.Fatalf("Status = (%q, %q), want error with lastErr", st, lastErr)
	}
	m.Stop("bad-up")
	if st, _, _ := m.Status("bad-up"); st != "stopped" {
		t.Fatalf("after Stop status = %q, want stopped", st)
	}

	// Port already in use -> State error, then Stop clears it.
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer occupied.Close()
	got, err = m.Start(model.Tunnel{ID: "in-use", Kind: "socks5", ListenAddr: occupied.Addr().String()})
	if err == nil {
		t.Fatal("expected listen error on occupied port")
	}
	if got.State != "error" || got.Error == "" {
		t.Fatalf("returned tunnel = %+v, want error", got)
	}
	if st, _, _ := m.Status("in-use"); st != "error" {
		t.Fatalf("Status = %q, want error", st)
	}
}

// ---- forward ----------------------------------------------------------------

func TestForward(t *testing.T) {
	echo := startEcho(t)
	m := NewManager(nil)
	defer m.StopAll()

	got, err := m.Start(model.Tunnel{
		ID: "fwd", Kind: "forward", ListenAddr: "127.0.0.1:0", TargetAddr: echo.Addr(),
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if got.State != "running" || got.ListenAddr == "127.0.0.1:0" {
		t.Fatalf("unexpected tunnel: %+v", got)
	}
	c, err := net.DialTimeout("tcp", got.ListenAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial forward: %v", err)
	}
	defer c.Close()
	msg := "forward works"
	if _, err := c.Write([]byte(msg)); err != nil {
		t.Fatal(err)
	}
	if s := readN(t, c, len(msg), 2*time.Second); s != msg {
		t.Fatalf("echo = %q, want %q", s, msg)
	}
	if st, conns, _ := m.Status("fwd"); st != "running" || conns != 1 {
		t.Fatalf("status = (%q, %d), want (running, 1)", st, conns)
	}
	_ = c.Close()
	waitFor(t, 2*time.Second, "forward connection closed", func() bool {
		_, conns, _ := m.Status("fwd")
		return conns == 0
	})

	// Forward target unreachable: connection is closed, tunnel stays running.
	closedAddr := reserveFreeAddr(t)
	dead, err := m.Start(model.Tunnel{ID: "fwd-dead", Kind: "forward", ListenAddr: "127.0.0.1:0", TargetAddr: closedAddr})
	if err != nil {
		t.Fatalf("start forward with dead target: %v", err)
	}
	dc, err := net.DialTimeout("tcp", dead.ListenAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial dead forward: %v", err)
	}
	_ = dc.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadAll(dc); err != nil && !isNormalErr(err) {
		t.Logf("read from closed forward: %v", err)
	}
	_ = dc.Close()
	waitFor(t, 5*time.Second, "dead-target error recorded", func() bool {
		st, _, lastErr := m.Status("fwd-dead")
		return st == "running" && lastErr != ""
	})
}

// ---- listen -----------------------------------------------------------------

func TestListenReverse(t *testing.T) {
	rec := newRecorder()
	var m *Manager
	notify := func(kind, action, text string, ok bool, data map[string]any) {
		// Re-entrant calls inside Notify verify the manager holds no lock.
		if m != nil {
			_, _, _ = m.Status("t-listen")
		}
		if kind == "reverse" && action == "connected" && m != nil {
			if cid, ok := data["connID"].(string); ok {
				if err := m.WriteConn(cid, "banner>"); err != nil {
					t.Errorf("WriteConn inside connected callback: %v", err)
				}
			}
		}
		rec.notify(kind, action, text, ok, data)
	}
	m = NewManager(notify)
	defer m.StopAll()

	got, err := m.Start(model.Tunnel{ID: "t-listen", Kind: "listen", ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if got.State != "running" || got.ListenAddr == "127.0.0.1:0" {
		t.Fatalf("unexpected tunnel: %+v", got)
	}

	client, err := net.DialTimeout("tcp", got.ListenAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial listener: %v", err)
	}
	connected := rec.wait(t, 3*time.Second, func(e event) bool {
		return e.kind == "reverse" && e.action == "connected"
	})
	if !connected.ok {
		t.Fatalf("connected ok = false")
	}
	cid, _ := connected.data["connID"].(string)
	if cid == "" {
		t.Fatalf("missing connID in %v", connected.data)
	}
	if connected.data["tunnelId"] != "t-listen" {
		t.Fatalf("tunnelId = %v", connected.data["tunnelId"])
	}
	if connected.data["listenAddr"] != got.ListenAddr {
		t.Fatalf("listenAddr = %v, want %q", connected.data["listenAddr"], got.ListenAddr)
	}
	remote, _ := connected.data["remote"].(string)
	if remote == "" || connected.text != remote {
		t.Fatalf("remote = %q, text = %q", remote, connected.text)
	}

	// Banner written from inside the connected callback arrives at the client.
	if s := readN(t, client, len("banner>"), 2*time.Second); s != "banner>" {
		t.Fatalf("banner = %q", s)
	}

	if _, err := client.Write([]byte("id\r\n")); err != nil {
		t.Fatal(err)
	}
	out := rec.wait(t, 3*time.Second, func(e event) bool {
		return e.kind == "terminal" && e.action == "output" && e.data["connID"] == cid
	})
	if !out.ok {
		t.Fatalf("output ok = false")
	}
	if txt, _ := out.data["output"].(string); !strings.Contains(txt, "id") {
		t.Fatalf("output = %q, want it to contain %q", txt, "id")
	}
	if out.data["tunnelId"] != "t-listen" {
		t.Fatalf("output tunnelId = %v", out.data["tunnelId"])
	}

	if st, conns, _ := m.Status("t-listen"); st != "running" || conns != 1 {
		t.Fatalf("status = (%q, %d), want (running, 1)", st, conns)
	}

	if err := m.WriteConn(cid, "second"); err != nil {
		t.Fatalf("WriteConn: %v", err)
	}
	if s := readN(t, client, len("second"), 2*time.Second); s != "second" {
		t.Fatalf("WriteConn payload = %q", s)
	}

	// Client disconnect -> disconnected event, connection unregistered.
	_ = client.Close()
	disc := rec.wait(t, 3*time.Second, func(e event) bool {
		return e.kind == "reverse" && e.action == "disconnected" && e.data["connID"] == cid
	})
	if disc.ok {
		t.Fatal("disconnected ok = true, want false")
	}
	if disc.text != "" {
		t.Fatalf("disconnected text = %q, want empty", disc.text)
	}
	if disc.data["tunnelId"] != "t-listen" {
		t.Fatalf("disconnected tunnelId = %v", disc.data["tunnelId"])
	}
	waitFor(t, 2*time.Second, "listen conns to drop", func() bool {
		st, conns, _ := m.Status("t-listen")
		return st == "running" && conns == 0
	})
	if err := m.WriteConn(cid, "after-close"); err == nil {
		t.Fatal("WriteConn after disconnect should fail")
	}

	// CloseConn on a second accepted connection.
	client2, err := net.DialTimeout("tcp", got.ListenAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial listener 2: %v", err)
	}
	defer client2.Close()
	conn2 := rec.wait(t, 3*time.Second, func(e event) bool {
		return e.kind == "reverse" && e.action == "connected" && e.data["connID"] != cid
	})
	cid2, _ := conn2.data["connID"].(string)
	if _, err := readN2(client2, len("banner>"), 2*time.Second); err != nil {
		t.Fatalf("banner2: %v", err)
	}
	if err := m.CloseConn(cid2); err != nil {
		t.Fatalf("CloseConn: %v", err)
	}
	rec.wait(t, 3*time.Second, func(e event) bool {
		return e.kind == "reverse" && e.action == "disconnected" && e.data["connID"] == cid2
	})
	if err := m.WriteConn(cid2, "x"); err == nil {
		t.Fatal("WriteConn on closed conn should fail")
	}
	if err := m.CloseConn("c-does-not-exist"); err == nil {
		t.Fatal("CloseConn on unknown id should fail")
	}
	if err := m.WriteConn("c-does-not-exist", "x"); err == nil {
		t.Fatal("WriteConn on unknown id should fail")
	}

	// Stop closes listener and any live connections.
	client3, err := net.DialTimeout("tcp", got.ListenAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial listener 3: %v", err)
	}
	defer client3.Close()
	rec.wait(t, 3*time.Second, func(e event) bool {
		return e.kind == "reverse" && e.action == "connected" && e.data["connID"] != cid && e.data["connID"] != cid2
	})
	m.Stop("t-listen")
	if st, conns, _ := m.Status("t-listen"); st != "stopped" || conns != 0 {
		t.Fatalf("after Stop status = (%q, %d), want (stopped, 0)", st, conns)
	}
	if _, err := net.DialTimeout("tcp", got.ListenAddr, 500*time.Millisecond); err == nil {
		t.Fatal("listener still accepting after Stop")
	}
}

func readN2(c net.Conn, n int, timeout time.Duration) (string, error) {
	_ = c.SetReadDeadline(time.Now().Add(timeout))
	defer c.SetReadDeadline(time.Time{})
	buf := make([]byte, n)
	_, err := io.ReadFull(c, buf)
	return string(buf), err
}

// ---- lifecycle --------------------------------------------------------------

func TestStartStopIdempotentAndStopAll(t *testing.T) {
	echo := startEcho(t)
	m := NewManager(nil)

	first, err := m.Start(model.Tunnel{ID: "dup", Kind: "socks5", ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("first start: %v", err)
	}
	second, err := m.Start(model.Tunnel{ID: "dup", Kind: "socks5", ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("second start: %v", err)
	}
	if st, _, _ := m.Status("dup"); st != "running" {
		t.Fatalf("status after re-start = %q, want running", st)
	}
	// The old listener must have been closed by the duplicate Start.
	if c, err := net.DialTimeout("tcp", first.ListenAddr, 500*time.Millisecond); err == nil {
		_ = c.Close()
		t.Fatalf("old listener %s still accepting after duplicate Start", first.ListenAddr)
	}
	// The new listener works.
	dialer, err := proxy.SOCKS5("tcp", second.ListenAddr, nil, proxy.Direct)
	if err != nil {
		t.Fatalf("proxy.SOCKS5: %v", err)
	}
	c, err := dialer.Dial("tcp", echo.Addr())
	if err != nil {
		t.Fatalf("dial new listener: %v", err)
	}
	_ = c.Close()

	// Stop is idempotent.
	m.Stop("dup")
	m.Stop("dup")
	m.Stop("never-existed")
	if st, conns, lastErr := m.Status("dup"); st != "stopped" || conns != 0 || lastErr != "" {
		t.Fatalf("after Stop = (%q, %d, %q)", st, conns, lastErr)
	}

	// StopAll stops every kind of live tunnel.
	s1, err := m.Start(model.Tunnel{ID: "all-socks", Kind: "socks5", ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	l1, err := m.Start(model.Tunnel{ID: "all-listen", Kind: "listen", ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	f1, err := m.Start(model.Tunnel{ID: "all-fwd", Kind: "forward", ListenAddr: "127.0.0.1:0", TargetAddr: echo.Addr()})
	if err != nil {
		t.Fatal(err)
	}
	// Open a reverse connection so StopAll has to close it too.
	rc, err := net.DialTimeout("tcp", l1.ListenAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial listen: %v", err)
	}
	defer rc.Close()

	done := make(chan struct{})
	go func() {
		m.StopAll()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("StopAll did not return promptly")
	}
	for _, id := range []string{"all-socks", "all-listen", "all-fwd"} {
		if st, conns, _ := m.Status(id); st != "stopped" || conns != 0 {
			t.Fatalf("%s after StopAll = (%q, %d), want (stopped, 0)", id, st, conns)
		}
	}
	for _, addr := range []string{s1.ListenAddr, l1.ListenAddr, f1.ListenAddr} {
		if c, err := net.DialTimeout("tcp", addr, 400*time.Millisecond); err == nil {
			_ = c.Close()
			t.Fatalf("listener %s still accepting after StopAll", addr)
		}
	}
	// StopAll is idempotent.
	m.StopAll()
}

// ---- preflight --------------------------------------------------------------

func TestPreflight(t *testing.T) {
	echo := startEcho(t)
	m := NewManager(nil)

	free := reserveFreeAddr(t)
	res, err := m.Preflight(model.TunnelRequest{Kind: "socks5", ListenAddr: free})
	if err != nil {
		t.Fatalf("Preflight socks5 returned error: %v", err)
	}
	if !res.OK || res.Message != "listen addr available" {
		t.Fatalf("socks5 free = %+v", res)
	}

	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	res, err = m.Preflight(model.TunnelRequest{Kind: "socks5", ListenAddr: occupied.Addr().String()})
	if err != nil {
		t.Fatalf("Preflight occupied returned error: %v", err)
	}
	if res.OK || res.Message == "" {
		t.Fatalf("socks5 occupied = %+v, want OK:false with message", res)
	}

	res, err = m.Preflight(model.TunnelRequest{Kind: "listen", ListenAddr: free})
	if err != nil || !res.OK {
		t.Fatalf("listen free = (%+v, %v)", res, err)
	}
	res, err = m.Preflight(model.TunnelRequest{Kind: "listen", ListenAddr: occupied.Addr().String()})
	if err != nil || res.OK {
		t.Fatalf("listen occupied = (%+v, %v)", res, err)
	}

	res, err = m.Preflight(model.TunnelRequest{Kind: "forward", TargetAddr: echo.Addr()})
	if err != nil || !res.OK || res.Message == "" {
		t.Fatalf("forward reachable = (%+v, %v)", res, err)
	}

	closedAddr := reserveFreeAddr(t)
	res, err = m.Preflight(model.TunnelRequest{Kind: "forward", TargetAddr: closedAddr})
	if err != nil {
		t.Fatalf("forward unreachable returned error: %v", err)
	}
	if res.OK || res.Message == "" {
		t.Fatalf("forward unreachable = %+v, want OK:false", res)
	}

	res, err = m.Preflight(model.TunnelRequest{Kind: "forward"})
	if err != nil || res.OK || res.Message == "" {
		t.Fatalf("forward empty target = (%+v, %v)", res, err)
	}

	res, err = m.Preflight(model.TunnelRequest{Kind: "bogus"})
	if err != nil || res.OK {
		t.Fatalf("bogus kind = (%+v, %v)", res, err)
	}

	res, err = m.Preflight(model.TunnelRequest{Kind: "socks5", ListenAddr: free, Upstream: "ftp://127.0.0.1:21"})
	if err != nil || res.OK {
		t.Fatalf("bad upstream = (%+v, %v)", res, err)
	}

	// Preflight must never leave a tunnel registered in the manager.
	if st, conns, _ := m.Status("anything"); st != "stopped" || conns != 0 {
		t.Fatalf("unexpected live status after preflight: %q %d", st, conns)
	}
}

func TestSetNotify(t *testing.T) {
	rec := newRecorder()
	m := NewManager(nil)
	defer m.StopAll()
	m.SetNotify(rec.notify)

	got, err := m.Start(model.Tunnel{ID: "l", Kind: "listen", ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.DialTimeout("tcp", got.ListenAddr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	rec.wait(t, 2*time.Second, func(e event) bool { return e.action == "connected" })
}
