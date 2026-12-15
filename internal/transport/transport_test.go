package transport

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseProxy(t *testing.T) {
	good := []string{"", "direct", "DIRECT", " direct ", "socks5://127.0.0.1:1080", "socks5://user:pass@10.0.0.1:1081"}
	for _, p := range good {
		if _, err := parseProxy(p); err != nil {
			t.Errorf("parseProxy(%q) unexpected error: %v", p, err)
		}
	}
	bad := []string{
		"http://127.0.0.1:8080",
		"socks4://127.0.0.1:1080",
		"socks5://127.0.0.1",
		"socks5://:1080",
		"socks5://127.0.0.1:1080/path",
		"://bad",
	}
	for _, p := range bad {
		if _, err := parseProxy(p); err == nil {
			t.Errorf("parseProxy(%q) expected error, got nil", p)
		}
	}
}

func TestNewHTTPClientRejectsBadProxy(t *testing.T) {
	if _, err := NewHTTPClient("http://127.0.0.1:8080", time.Second); err == nil {
		t.Fatal("expected error for http:// proxy")
	}
	if _, err := DialContext("socks5://host-without-port"); err == nil {
		t.Fatal("expected error for missing port")
	}
}

func TestNewHTTPClientDirectIgnoresEnv(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok-direct")
	}))
	defer srv.Close()

	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("ALL_PROXY", "socks5://127.0.0.1:1")

	client, err := NewHTTPClient("", 3*time.Second)
	if err != nil {
		t.Fatalf("NewHTTPClient: %v", err)
	}
	tr, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport type = %T, want *http.Transport", client.Transport)
	}
	if tr.Proxy != nil {
		t.Fatal("transport must not read environment proxies (Proxy != nil)")
	}
	if client.Timeout != 3*time.Second {
		t.Fatalf("client.Timeout = %v, want 3s", client.Timeout)
	}

	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("GET direct failed: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "ok-direct" {
		t.Fatalf("body = %q", body)
	}

	direct, err := NewHTTPClient("direct", 2*time.Second)
	if err != nil {
		t.Fatalf("NewHTTPClient(direct): %v", err)
	}
	resp2, err := direct.Get(srv.URL)
	if err != nil {
		t.Fatalf("GET with direct failed: %v", err)
	}
	resp2.Body.Close()
}

func TestDialContextDirect(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		_, _ = c.Write([]byte("ping"))
		c.Close()
	}()
	dial, err := DialContext("direct")
	if err != nil {
		t.Fatalf("DialContext: %v", err)
	}
	conn, err := dial(context.Background(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	buf := make([]byte, 4)
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(buf) != "ping" {
		t.Fatalf("got %q", buf)
	}
}

func TestSOCKS5Proxy(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "via-socks5")
	}))
	defer target.Close()

	for _, tc := range []struct {
		name     string
		user     string
		pass     string
		badPass  bool
		wantAuth int32
	}{
		{name: "no-auth"},
		{name: "user-pass", user: "alice", pass: "s3cret", wantAuth: 1},
		{name: "wrong-pass", user: "alice", pass: "nope", badPass: true, wantAuth: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const serverPass = "s3cret"
			serverUser := ""
			if tc.user != "" {
				serverUser = tc.user
			}
			addr, authCount, closeFn := startFakeSOCKS5(t, serverUser, serverPass)
			defer closeFn()

			proxyURL := "socks5://" + addr
			if tc.user != "" {
				proxyURL = "socks5://" + tc.user + ":" + tc.pass + "@" + addr
			}
			client, err := NewHTTPClient(proxyURL, 5*time.Second)
			if err != nil {
				t.Fatalf("NewHTTPClient: %v", err)
			}
			defer client.CloseIdleConnections()
			resp, err := client.Get(target.URL)
			if tc.badPass {
				if err == nil {
					resp.Body.Close()
					t.Fatal("expected auth failure, got success")
				}
				if got := atomic.LoadInt32(authCount); got != 1 {
					t.Fatalf("auth attempts = %d, want 1", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("GET via socks5 failed: %v", err)
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			if string(body) != "via-socks5" {
				t.Fatalf("body = %q", body)
			}
			if got := atomic.LoadInt32(authCount); got != tc.wantAuth {
				t.Fatalf("auth attempts = %d, want %d", got, tc.wantAuth)
			}
		})
	}
}

// startFakeSOCKS5 runs a minimal RFC1928/RFC1929 SOCKS5 CONNECT proxy that
// relays to the requested target. It returns the listen address, a counter of
// username/password auth exchanges and a cleanup function.
func startFakeSOCKS5(t *testing.T, user, pass string) (string, *int32, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen fake socks5: %v", err)
	}
	var authCount int32
	var wg sync.WaitGroup
	requireAuth := user != ""
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				select {
				case <-stop:
					return
				default:
					return
				}
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				handleSOCKS5Conn(c, requireAuth, user, pass, &authCount)
			}(conn)
		}
	}()
	closeFn := func() {
		close(stop)
		_ = ln.Close()
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
	return ln.Addr().String(), &authCount, closeFn
}

func handleSOCKS5Conn(c net.Conn, requireAuth bool, user, pass string, authCount *int32) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))

	// Greeting: VER NMETHODS METHODS...
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(c, hdr); err != nil || hdr[0] != 5 {
		return
	}
	methods := make([]byte, int(hdr[1]))
	if _, err := io.ReadFull(c, methods); err != nil {
		return
	}
	offersAuth := false
	for _, m := range methods {
		if m == 0x02 {
			offersAuth = true
		}
	}
	method := byte(0x00)
	if requireAuth {
		if !offersAuth {
			_, _ = c.Write([]byte{0x05, 0xFF})
			return
		}
		method = 0x02
	}
	if _, err := c.Write([]byte{0x05, method}); err != nil {
		return
	}
	if method == 0x02 {
		atomic.AddInt32(authCount, 1)
		vh := make([]byte, 2)
		if _, err := io.ReadFull(c, vh); err != nil || vh[0] != 1 {
			return
		}
		u := make([]byte, int(vh[1]))
		if _, err := io.ReadFull(c, u); err != nil {
			return
		}
		pl := make([]byte, 1)
		if _, err := io.ReadFull(c, pl); err != nil {
			return
		}
		p := make([]byte, int(pl[0]))
		if _, err := io.ReadFull(c, p); err != nil {
			return
		}
		if string(u) != user || string(p) != pass {
			_, _ = c.Write([]byte{0x01, 0x01})
			return
		}
		if _, err := c.Write([]byte{0x01, 0x00}); err != nil {
			return
		}
	}

	// CONNECT request: VER CMD RSV ATYP DST.ADDR DST.PORT
	req := make([]byte, 4)
	if _, err := io.ReadFull(c, req); err != nil || req[0] != 5 || req[1] != 1 {
		return
	}
	var host string
	switch req[3] {
	case 0x01:
		ip := make([]byte, 4)
		if _, err := io.ReadFull(c, ip); err != nil {
			return
		}
		host = net.IP(ip).String()
	case 0x03:
		l := make([]byte, 1)
		if _, err := io.ReadFull(c, l); err != nil {
			return
		}
		name := make([]byte, int(l[0]))
		if _, err := io.ReadFull(c, name); err != nil {
			return
		}
		host = string(name)
	case 0x04:
		ip := make([]byte, 16)
		if _, err := io.ReadFull(c, ip); err != nil {
			return
		}
		host = net.IP(ip).String()
	default:
		_, _ = c.Write([]byte{0x05, 0x08, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	portBuf := make([]byte, 2)
	if _, err := io.ReadFull(c, portBuf); err != nil {
		return
	}
	port := binary.BigEndian.Uint16(portBuf)
	dst, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(int(port))), 3*time.Second)
	if err != nil {
		_, _ = c.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer dst.Close()
	if _, err := c.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0}); err != nil {
		return
	}
	_ = c.SetDeadline(time.Time{})
	var relay sync.WaitGroup
	relay.Add(2)
	go func() {
		defer relay.Done()
		_, _ = io.Copy(dst, c)
		if tc, ok := dst.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	go func() {
		defer relay.Done()
		_, _ = io.Copy(c, dst)
		if tc, ok := c.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	relay.Wait()
}
