package services

import (
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"logos/internal/model"
)

func TestParseProxyURL(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    proxyInfo
		wantErr bool
	}{
		{name: "host port", raw: "socks5://127.0.0.1:1080", want: proxyInfo{Addr: "127.0.0.1:1080"}},
		{name: "default port", raw: "socks5://proxy.lab", want: proxyInfo{Addr: "proxy.lab:1080"}},
		{name: "user pass", raw: "socks5://alice:s3cret@10.0.0.5:1081", want: proxyInfo{Addr: "10.0.0.5:1081", User: "alice", Pass: "s3cret", HasAuth: true}},
		{name: "escaped user pass", raw: "socks5://u%40corp:p%3A1@10.0.0.5:1081", want: proxyInfo{Addr: "10.0.0.5:1081", User: "u@corp", Pass: "p:1", HasAuth: true}},
		{name: "socks5h ipv6", raw: "socks5h://[::1]:9050", want: proxyInfo{Addr: "[::1]:9050"}},
		{name: "empty", raw: "  ", wantErr: true},
		{name: "bad scheme", raw: "http://127.0.0.1:8080", wantErr: true},
		{name: "no host", raw: "socks5://:1080", wantErr: true},
		{name: "no scheme", raw: "127.0.0.1:1080", wantErr: true},
		{name: "bad port", raw: "socks5://127.0.0.1:abc", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseProxyURL(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseProxyURL(%q) expected error, got %+v", tc.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseProxyURL(%q) unexpected error: %v", tc.raw, err)
			}
			if *got != tc.want {
				t.Fatalf("parseProxyURL(%q) = %+v, want %+v", tc.raw, *got, tc.want)
			}
		})
	}
}

func TestServiceAddr(t *testing.T) {
	cases := []struct {
		name    string
		conn    model.ServiceConn
		typ     string
		want    string
		wantErr bool
	}{
		{name: "explicit port", conn: model.ServiceConn{Host: "10.0.0.1", Port: 16379}, typ: "redis", want: "10.0.0.1:16379"},
		{name: "redis default", conn: model.ServiceConn{Host: "10.0.0.1"}, typ: "redis", want: "10.0.0.1:6379"},
		{name: "mysql default", conn: model.ServiceConn{Host: "db"}, typ: "mysql", want: "db:3306"},
		{name: "ftp default", conn: model.ServiceConn{Host: "ftp"}, typ: "ftp", want: "ftp:21"},
		{name: "ssh default", conn: model.ServiceConn{Host: "box"}, typ: "ssh", want: "box:22"},
		{name: "smb default", conn: model.ServiceConn{Host: "box"}, typ: "smb", want: "box:445"},
		{name: "memcached default", conn: model.ServiceConn{Host: "c"}, typ: "memcached", want: "c:11211"},
		{name: "mongodb default", conn: model.ServiceConn{Host: "m"}, typ: "mongodb", want: "m:27017"},
		{name: "es default", conn: model.ServiceConn{Host: "e"}, typ: "elasticsearch", want: "e:9200"},
		{name: "host has port", conn: model.ServiceConn{Host: "10.0.0.9:6380"}, typ: "redis", want: "10.0.0.9:6380"},
		{name: "host has port and explicit port", conn: model.ServiceConn{Host: "10.0.0.9:6380", Port: 7000}, typ: "redis", want: "10.0.0.9:7000"},
		{name: "missing host", conn: model.ServiceConn{}, typ: "redis", wantErr: true},
		{name: "generic missing port", conn: model.ServiceConn{Host: "1.2.3.4"}, typ: "generic", wantErr: true},
		{name: "port out of range", conn: model.ServiceConn{Host: "1.2.3.4", Port: 70000}, typ: "redis", wantErr: true},
		{name: "ipv6", conn: model.ServiceConn{Host: "::1", Port: 6379}, typ: "redis", want: "[::1]:6379"},
		{name: "ipv6 brackets", conn: model.ServiceConn{Host: "[::1]", Port: 6379}, typ: "redis", want: "[::1]:6379"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := serviceAddr(tc.conn, tc.typ)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("serviceAddr() expected error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("serviceAddr() unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("serviceAddr() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNewDialerInvalidProxy(t *testing.T) {
	conn := model.ServiceConn{Host: "127.0.0.1", Port: 1, Extra: map[string]string{"proxy": "http://127.0.0.1:8080"}}
	if _, err := newDialer(conn, time.Second); err == nil {
		t.Fatal("expected error for unsupported proxy scheme")
	}
	conn.Extra["proxy"] = "not a url :::"
	if _, err := newDialer(conn, time.Second); err == nil {
		t.Fatal("expected error for malformed proxy url")
	}
}

func TestDialerDirect(t *testing.T) {
	ln := startEchoServer(t)
	defer ln.Close()

	d, err := newDialer(model.ServiceConn{}, time.Second)
	if err != nil {
		t.Fatalf("newDialer: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, err := d.DialContext(ctx, "tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	if msg := roundTrip(t, c, "hello"); msg != "hello" {
		t.Fatalf("echo = %q, want hello", msg)
	}
}

// fakeSOCKS5 is a minimal SOCKS5 server used to verify proxy dialing and auth.
type fakeSOCKS5 struct {
	ln       net.Listener
	user     string
	pass     string
	needAuth bool
	hits     atomic.Int32
}

func startFakeSOCKS5(t *testing.T, user, pass string) *fakeSOCKS5 {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s := &fakeSOCKS5{ln: ln, user: user, pass: pass, needAuth: user != "" || pass != ""}
	go s.serve()
	return s
}

func (s *fakeSOCKS5) Close() { _ = s.ln.Close() }

func (s *fakeSOCKS5) serve() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.hits.Add(1)
		go s.handle(c)
	}
}

func (s *fakeSOCKS5) handle(c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	// Greeting: VER NMETHODS METHODS...
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(c, hdr); err != nil || hdr[0] != 5 {
		return
	}
	methods := make([]byte, int(hdr[1]))
	if _, err := io.ReadFull(c, methods); err != nil {
		return
	}
	want := byte(0x00)
	if s.needAuth {
		want = 0x02
	}
	found := false
	for _, m := range methods {
		if m == want {
			found = true
		}
	}
	if !found {
		_, _ = c.Write([]byte{5, 0xff})
		return
	}
	if _, err := c.Write([]byte{5, want}); err != nil {
		return
	}
	if s.needAuth {
		// RFC1929: VER ULEN USER PLEN PASS
		head := make([]byte, 2)
		if _, err := io.ReadFull(c, head); err != nil {
			return
		}
		u := make([]byte, int(head[1]))
		if _, err := io.ReadFull(c, u); err != nil {
			return
		}
		pl, err := readByte(c)
		if err != nil {
			return
		}
		p := make([]byte, int(pl))
		if _, err := io.ReadFull(c, p); err != nil {
			return
		}
		if string(u) != s.user || string(p) != s.pass {
			_, _ = c.Write([]byte{1, 1})
			return
		}
		if _, err := c.Write([]byte{1, 0}); err != nil {
			return
		}
	}
	// Request: VER CMD RSV ATYP DST.ADDR DST.PORT
	req := make([]byte, 4)
	if _, err := io.ReadFull(c, req); err != nil || req[0] != 5 || req[1] != 1 {
		return
	}
	var host string
	switch req[3] {
	case 1:
		b := make([]byte, 4)
		if _, err := io.ReadFull(c, b); err != nil {
			return
		}
		host = net.IP(b).String()
	case 3:
		l, err := readByte(c)
		if err != nil {
			return
		}
		b := make([]byte, int(l))
		if _, err := io.ReadFull(c, b); err != nil {
			return
		}
		host = string(b)
	case 4:
		b := make([]byte, 16)
		if _, err := io.ReadFull(c, b); err != nil {
			return
		}
		host = net.IP(b).String()
	default:
		return
	}
	pb := make([]byte, 2)
	if _, err := io.ReadFull(c, pb); err != nil {
		return
	}
	port := int(pb[0])<<8 | int(pb[1])
	target, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 3*time.Second)
	if err != nil {
		_, _ = c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer target.Close()
	if _, err := c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(target, c)
		close(done)
	}()
	_, _ = io.Copy(c, target)
	<-done
}

func readByte(c net.Conn) (byte, error) {
	var b [1]byte
	_, err := io.ReadFull(c, b[:])
	return b[0], err
}

func TestDialerThroughSOCKS5(t *testing.T) {
	echo := startEchoServer(t)
	defer echo.Close()

	for _, tc := range []struct {
		name string
		user string
		pass string
		url  string
	}{
		{name: "no auth"},
		{name: "with auth", user: "alice", pass: "p@ss"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proxySrv := startFakeSOCKS5(t, tc.user, tc.pass)
			defer proxySrv.Close()
			proxyURL := "socks5://" + proxySrv.ln.Addr().String()
			if tc.user != "" {
				proxyURL = "socks5://" + tc.user + ":" + tc.pass + "@" + proxySrv.ln.Addr().String()
			}
			conn := model.ServiceConn{Extra: map[string]string{"proxy": proxyURL}}
			d, err := newDialer(conn, 2*time.Second)
			if err != nil {
				t.Fatalf("newDialer: %v", err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			c, err := d.DialContext(ctx, "tcp", echo.Addr().String())
			if err != nil {
				t.Fatalf("dial via proxy: %v", err)
			}
			defer c.Close()
			if msg := roundTrip(t, c, "through-proxy"); msg != "through-proxy" {
				t.Fatalf("echo = %q", msg)
			}
			if proxySrv.hits.Load() == 0 {
				t.Fatal("proxy was never contacted")
			}
		})
	}
}

func TestDialerProxyAuthFailure(t *testing.T) {
	echo := startEchoServer(t)
	defer echo.Close()
	proxySrv := startFakeSOCKS5(t, "alice", "right")
	defer proxySrv.Close()
	conn := model.ServiceConn{Extra: map[string]string{"proxy": "socks5://alice:wrong@" + proxySrv.ln.Addr().String()}}
	d, err := newDialer(conn, time.Second)
	if err != nil {
		t.Fatalf("newDialer: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if c, err := d.DialContext(ctx, "tcp", echo.Addr().String()); err == nil {
		c.Close()
		t.Fatal("expected dial error with wrong proxy credentials")
	}
}

func TestManagerCallRejectsInvalidProxy(t *testing.T) {
	m := NewManager()
	conn := model.ServiceConn{Type: "redis", Host: "127.0.0.1", Port: 1, Extra: map[string]string{"proxy": "http://127.0.0.1:8080"}}
	if _, err := m.Call(context.Background(), conn, "ping", nil); err == nil {
		t.Fatal("expected error for unsupported proxy scheme")
	}
	res, err := m.Test(context.Background(), conn)
	if err != nil {
		t.Fatalf("Test should not return go error: %v", err)
	}
	if res.OK {
		t.Fatal("Test should report failure for unsupported proxy scheme")
	}
	if res.Message == "" {
		t.Fatal("Test failure should carry a message")
	}
}

func TestManagerCallNilContextAndUnknownOp(t *testing.T) {
	m := NewManager()
	conn := model.ServiceConn{Type: "redis", Host: "127.0.0.1", Port: 1}
	if _, err := m.Call(context.Background(), conn, "bogus", nil); err == nil {
		t.Fatal("expected error for unknown redis op")
	}
	if _, err := m.Call(context.Background(), conn, "", nil); err == nil {
		t.Fatal("expected error for empty op")
	}
	// A nil ctx must not panic; with no server the call fails cleanly.
	_, err := m.Call(nil, conn, "unused-op", nil)
	if err == nil {
		t.Fatal("expected error")
	}
	var _ error = err
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("unexpected timeout for unknown op")
	}
}

func startEchoServer(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}(c)
		}
	}()
	return ln
}

func roundTrip(t *testing.T, c net.Conn, msg string) string {
	t.Helper()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.WriteString(c, msg); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, len(msg))
	if _, err := io.ReadFull(c, buf); err != nil {
		t.Fatalf("read: %v", err)
	}
	return string(buf)
}
