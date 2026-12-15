package services

import (
	"context"
	"net"
	"strconv"
	"strings"
	"testing"

	"logos/internal/model"
)

func TestGenericTCPProbe(t *testing.T) {
	// A local TCP listener that sends a banner and keeps the connection open.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = c.Write([]byte("SSH-2.0-FakeBanner\r\n"))
				buf := make([]byte, 64)
				for {
					if _, err := c.Read(buf); err != nil {
						return
					}
				}
			}(c)
		}
	}()
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)

	m := NewManager()
	ctx := context.Background()

	for _, typ := range []string{"smb", "mongodb", "generic", "postgres"} {
		conn := model.ServiceConn{Type: typ, Host: host, Port: port}
		tr, err := m.Test(ctx, conn)
		if err != nil {
			t.Fatalf("%s Test go error: %v", typ, err)
		}
		if !tr.OK || tr.Message != "tcp connected" {
			t.Fatalf("%s Test = %+v", typ, tr)
		}

		res, err := m.Call(ctx, conn, "ping", nil)
		if err != nil {
			t.Fatalf("%s ping: %v", typ, err)
		}
		if res.Data["message"] != "tcp connected" {
			t.Fatalf("%s ping = %+v", typ, res.Data)
		}

		_, err = m.Call(ctx, conn, "keys", nil)
		if err == nil {
			t.Fatalf("%s keys should not fake success", typ)
		}
		if !strings.Contains(err.Error(), "仅支持连通性探测") || err.Error() != unsupportedMessage {
			t.Fatalf("%s error = %v", typ, err)
		}
	}
}

func TestGenericTestFailure(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	m := NewManager()
	conn := model.ServiceConn{Type: "smb", Host: "127.0.0.1", Port: port}
	tr, err := m.Test(context.Background(), conn)
	if err != nil {
		t.Fatalf("Test go error: %v", err)
	}
	if tr.OK || tr.Message == "" || tr.LatencyMs < 0 {
		t.Fatalf("Test closed port = %+v", tr)
	}

	// generic without a port and without host:port must fail clearly.
	noPort := model.ServiceConn{Type: "generic", Host: "127.0.0.1"}
	tr, err = m.Test(context.Background(), noPort)
	if err != nil {
		t.Fatalf("Test go error: %v", err)
	}
	if tr.OK || !strings.Contains(tr.Message, "缺少端口") {
		t.Fatalf("Test no port = %+v", tr)
	}
	if _, err := m.Call(context.Background(), noPort, "ping", nil); err == nil {
		t.Fatal("ping without port should fail")
	}
}
