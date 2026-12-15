package tunnel

import (
	"net"
	"strings"
	"testing"
	"time"
)

func TestDialConnHandshakeVerification(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		// First connection mimics a web port (Apache-style HTTP response).
		c1, err := ln.Accept()
		if err != nil {
			return
		}
		_, _ = c1.Write([]byte("HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\n\r\n"))
		_ = c1.Close()

		// Second connection speaks the stable-agent banner.
		c2, err := ln.Accept()
		if err != nil {
			return
		}
		_, _ = c2.Write([]byte("LGS_STABLE:abc123\n"))
		buf := make([]byte, 16)
		_, _ = c2.Read(buf)
		_ = c2.Close()
	}()

	m := NewManager(nil)
	defer m.StopAll()

	if _, err := m.DialConn(ln.Addr().String(), time.Second, "abc123"); err == nil || !strings.Contains(err.Error(), "握手") {
		t.Fatalf("HTTP port should fail handshake verification, got %v", err)
	}
	cid, err := m.DialConn(ln.Addr().String(), time.Second, "abc123")
	if err != nil {
		t.Fatalf("valid handshake should connect: %v", err)
	}
	if err := m.WriteConn(cid, "id\r"); err != nil {
		t.Fatalf("WriteConn after handshake: %v", err)
	}
	_ = m.CloseConn(cid)
	<-done
}
