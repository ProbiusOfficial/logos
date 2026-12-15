package services

import (
	"bufio"
	"context"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"

	"logos/internal/model"
)

type fakeMemcached struct {
	ln net.Listener
	kv map[string]string
}

func startFakeMemcached(t *testing.T) *fakeMemcached {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s := &fakeMemcached{ln: ln, kv: map[string]string{"foo": "bar"}}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.handle(c)
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return s
}

func (s *fakeMemcached) conn(t *testing.T) model.ServiceConn {
	t.Helper()
	host, portStr, err := net.SplitHostPort(s.ln.Addr().String())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	port, _ := strconv.Atoi(portStr)
	return model.ServiceConn{Type: "memcached", Host: host, Port: port}
}

func (s *fakeMemcached) handle(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	for {
		line, err := readMemcachedLine(r)
		if err != nil {
			return
		}
		parts := strings.Fields(line)
		if len(parts) == 0 {
			continue
		}
		switch parts[0] {
		case "version":
			_, _ = io.WriteString(c, "VERSION 1.6.21\r\n")
		case "stats":
			_, _ = io.WriteString(c, "STAT curr_connections 1\r\nSTAT cmd_get 2\r\nEND\r\n")
		case "get":
			if len(parts) < 2 {
				_, _ = io.WriteString(c, "ERROR\r\n")
				continue
			}
			v, ok := s.kv[parts[1]]
			if !ok {
				_, _ = io.WriteString(c, "END\r\n")
				continue
			}
			_, _ = io.WriteString(c, "VALUE "+parts[1]+" 0 "+strconv.Itoa(len(v))+"\r\n"+v+"\r\nEND\r\n")
		default:
			_, _ = io.WriteString(c, "ERROR\r\n")
		}
	}
}

func TestMemcachedOps(t *testing.T) {
	srv := startFakeMemcached(t)
	m := NewManager()
	ctx := context.Background()
	conn := srv.conn(t)

	res, err := m.Call(ctx, conn, "version", nil)
	if err != nil {
		t.Fatalf("version: %v", err)
	}
	if res.Data["version"] != "1.6.21" {
		t.Fatalf("version = %v", res.Data["version"])
	}

	res, err = m.Call(ctx, conn, "stats", nil)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	stats, ok := res.Data["stats"].(map[string]string)
	if !ok || stats["curr_connections"] != "1" || stats["cmd_get"] != "2" {
		t.Fatalf("stats = %#v", res.Data["stats"])
	}

	res, err = m.Call(ctx, conn, "get", map[string]any{"key": "foo"})
	if err != nil {
		t.Fatalf("get foo: %v", err)
	}
	if res.Data["value"] != "bar" {
		t.Fatalf("get foo = %v", res.Data["value"])
	}

	res, err = m.Call(ctx, conn, "get", map[string]any{"key": "missing"})
	if err != nil {
		t.Fatalf("get missing: %v", err)
	}
	if res.Data["value"] != "" {
		t.Fatalf("get missing = %q", res.Data["value"])
	}

	if _, err := m.Call(ctx, conn, "get", map[string]any{}); err == nil {
		t.Fatal("missing key should fail")
	}
	if _, err := m.Call(ctx, conn, "get", map[string]any{"key": "bad key"}); err == nil {
		t.Fatal("key with space should fail")
	}
	if _, err := m.Call(ctx, conn, "bogus", nil); err == nil {
		t.Fatal("unknown op should fail")
	}

	tr, err := m.Test(ctx, conn)
	if err != nil {
		t.Fatalf("Test go error: %v", err)
	}
	if !tr.OK || !strings.Contains(tr.Message, "1.6.21") {
		t.Fatalf("Test = %+v", tr)
	}

	res, err = m.Call(ctx, conn, "ping", nil)
	if err != nil {
		t.Fatalf("ping: %v", err)
	}
	if res.Data["message"] != "tcp connected" {
		t.Fatalf("ping = %+v", res.Data)
	}
}
