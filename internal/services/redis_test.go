package services

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"path"
	"strconv"
	"strings"
	"sync"
	"testing"

	"logos/internal/model"
)

type fakeRedisEntry struct {
	typ  string
	str  string
	hash map[string]string
}

type fakeRedisServer struct {
	ln          net.Listener
	mu          sync.Mutex
	entries     map[string]*fakeRedisEntry
	user        string
	pass        string
	requireAuth bool
	memoryErr   bool
}

func startFakeRedis(t *testing.T) *fakeRedisServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s := &fakeRedisServer{ln: ln, entries: map[string]*fakeRedisEntry{}}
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

func (s *fakeRedisServer) conn(t *testing.T, extra map[string]string) model.ServiceConn {
	t.Helper()
	host, portStr, err := net.SplitHostPort(s.ln.Addr().String())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	port, _ := strconv.Atoi(portStr)
	return model.ServiceConn{
		Type:     "redis",
		Host:     host,
		Port:     port,
		Username: s.user,
		Password: s.pass,
		Extra:    extra,
	}
}

func (s *fakeRedisServer) handle(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	authed := !s.requireAuth
	w := func(format string, args ...any) bool {
		_, err := fmt.Fprintf(c, format, args...)
		return err == nil
	}
	for {
		args, err := readRESPCommand(r)
		if err != nil {
			return
		}
		if len(args) == 0 {
			continue
		}
		cmd := strings.ToUpper(args[0])
		// go-redis v9 attempts HELLO 3; reply with a Redis error so it falls
		// back to RESP2 + AUTH/SELECT.
		if cmd != "HELLO" && cmd != "AUTH" && !authed {
			if !w("-NOAUTH Authentication required.\r\n") {
				return
			}
			continue
		}
		switch cmd {
		case "HELLO":
			w("-ERR unknown command 'HELLO'\r\n")
		case "AUTH":
			ok := false
			if len(args) == 2 {
				ok = args[1] == s.pass
			} else if len(args) == 3 {
				ok = args[1] == s.user && args[2] == s.pass
			}
			if ok {
				authed = true
				w("+OK\r\n")
			} else {
				w("-WRONGPASS invalid username-password pair or user is disabled.\r\n")
			}
		case "SELECT", "CLIENT":
			w("+OK\r\n")
		case "PING":
			w("+PONG\r\n")
		case "ECHO":
			if len(args) < 2 {
				w("-ERR wrong number of arguments for 'echo' command\r\n")
				continue
			}
			w("%s", respBulk(args[1]))
		case "SET":
			if len(args) < 3 {
				w("-ERR wrong number of arguments for 'set' command\r\n")
				continue
			}
			s.mu.Lock()
			s.entries[args[1]] = &fakeRedisEntry{typ: "string", str: args[2]}
			s.mu.Unlock()
			w("+OK\r\n")
		case "GET":
			s.mu.Lock()
			e := s.entries[args[1]]
			s.mu.Unlock()
			if e == nil || e.typ != "string" {
				w("$-1\r\n")
			} else {
				w("%s", respBulk(e.str))
			}
		case "TYPE":
			s.mu.Lock()
			e := s.entries[args[1]]
			s.mu.Unlock()
			if e == nil {
				w("+none\r\n")
			} else {
				w("+%s\r\n", e.typ)
			}
		case "TTL":
			s.mu.Lock()
			e := s.entries[args[1]]
			s.mu.Unlock()
			if e == nil {
				w(":-2\r\n")
			} else {
				w(":100\r\n")
			}
		case "MEMORY":
			if s.memoryErr {
				w("-ERR unknown command 'MEMORY'\r\n")
				continue
			}
			key := ""
			if len(args) > 2 {
				key = args[2]
			}
			s.mu.Lock()
			e := s.entries[key]
			s.mu.Unlock()
			if e == nil {
				w(":0\r\n")
			} else {
				w(":42\r\n")
			}
		case "SCAN":
			cursor := "0"
			pattern := "*"
			for i := 1; i < len(args); i++ {
				switch strings.ToUpper(args[i]) {
				case "MATCH":
					if i+1 < len(args) {
						pattern = args[i+1]
						i++
					}
				case "COUNT":
					if i+1 < len(args) {
						i++
					}
				default:
					if i == 1 {
						cursor = args[i]
					}
				}
			}
			s.mu.Lock()
			keys := make([]string, 0, len(s.entries))
			for k := range s.entries {
				if ok, _ := path.Match(pattern, k); ok {
					keys = append(keys, k)
				}
			}
			s.mu.Unlock()
			next := "0"
			if cursor != "0" {
				next = "0"
			}
			var b strings.Builder
			b.WriteString("*2\r\n")
			b.WriteString(respBulk(next))
			b.WriteString(fmt.Sprintf("*%d\r\n", len(keys)))
			for _, k := range keys {
				b.WriteString(respBulk(k))
			}
			w("%s", b.String())
		case "HGETALL":
			s.mu.Lock()
			e := s.entries[args[1]]
			s.mu.Unlock()
			if e == nil || e.typ != "hash" {
				w("*0\r\n")
				continue
			}
			var b strings.Builder
			b.WriteString(fmt.Sprintf("*%d\r\n", len(e.hash)*2))
			for k, v := range e.hash {
				b.WriteString(respBulk(k))
				b.WriteString(respBulk(v))
			}
			w("%s", b.String())
		case "INFO":
			w("%s", respBulk("# Server\r\nredis_version:7.2.4\r\nredis_mode:standalone\r\n"))
		default:
			w("-ERR unknown command '%s'\r\n", args[0])
		}
	}
}

func respBulk(s string) string {
	return fmt.Sprintf("$%d\r\n%s\r\n", len(s), s)
}

func readRESPCommand(r *bufio.Reader) ([]string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return nil, nil
	}
	if !strings.HasPrefix(line, "*") {
		return strings.Fields(line), nil
	}
	n, err := strconv.Atoi(line[1:])
	if err != nil || n < 0 {
		return nil, fmt.Errorf("bad array header %q", line)
	}
	args := make([]string, 0, n)
	for i := 0; i < n; i++ {
		h, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		h = strings.TrimRight(h, "\r\n")
		if !strings.HasPrefix(h, "$") {
			return nil, fmt.Errorf("bad bulk header %q", h)
		}
		l, err := strconv.Atoi(h[1:])
		if err != nil || l < 0 {
			return nil, fmt.Errorf("bad bulk length %q", h)
		}
		buf := make([]byte, l+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		args = append(args, string(buf[:l]))
	}
	return args, nil
}

func TestRedisPingAndAuth(t *testing.T) {
	srv := startFakeRedis(t)
	srv.requireAuth = true
	srv.user = "alice"
	srv.pass = "secret"
	m := NewManager()
	ctx := context.Background()

	conn := srv.conn(t, nil)
	res, err := m.Call(ctx, conn, "ping", nil)
	if err != nil {
		t.Fatalf("ping: %v", err)
	}
	if !res.OK || res.Data["message"] != "PONG" {
		t.Fatalf("ping result = %+v", res)
	}

	tr, err := m.Test(ctx, conn)
	if err != nil {
		t.Fatalf("Test returned go error: %v", err)
	}
	if !tr.OK || !strings.Contains(tr.Message, "redis PONG") || !strings.Contains(tr.Message, "7.2.4") {
		t.Fatalf("Test = %+v", tr)
	}

	bad := conn
	bad.Password = "wrong"
	if _, err := m.Call(ctx, bad, "ping", nil); err == nil {
		t.Fatal("expected ping error with wrong password")
	}
	tr, err = m.Test(ctx, bad)
	if err != nil {
		t.Fatalf("Test should not return go error: %v", err)
	}
	if tr.OK || tr.Message == "" {
		t.Fatalf("Test wrong password = %+v", tr)
	}
}

func TestRedisCmd(t *testing.T) {
	srv := startFakeRedis(t)
	m := NewManager()
	ctx := context.Background()
	conn := srv.conn(t, nil)

	res, err := m.Call(ctx, conn, "cmd", map[string]any{"args": []any{"SET", "k", "v1"}})
	if err != nil {
		t.Fatalf("cmd SET: %v", err)
	}
	if res.Data["reply"] != "OK" {
		t.Fatalf("SET reply = %v", res.Data["reply"])
	}

	res, err = m.Call(ctx, conn, "cmd", map[string]any{"command": `GET "k"`})
	if err != nil {
		t.Fatalf("cmd GET: %v", err)
	}
	if res.Data["reply"] != "v1" {
		t.Fatalf("GET reply = %v", res.Data["reply"])
	}

	res, err = m.Call(ctx, conn, "cmd", map[string]any{"command": `ECHO "hello world"`})
	if err != nil {
		t.Fatalf("cmd ECHO: %v", err)
	}
	if res.Data["reply"] != "hello world" {
		t.Fatalf("ECHO reply = %v", res.Data["reply"])
	}

	res, err = m.Call(ctx, conn, "cmd", map[string]any{"command": "GET missing"})
	if err != nil {
		t.Fatalf("cmd GET missing: %v", err)
	}
	if res.Data["reply"] != "(nil)" {
		t.Fatalf("GET missing reply = %v", res.Data["reply"])
	}

	if _, err := m.Call(ctx, conn, "cmd", map[string]any{"command": "NOSUCHCMD x"}); err == nil {
		t.Fatal("expected error for unknown redis command")
	}
	if _, err := m.Call(ctx, conn, "cmd", map[string]any{"command": `GET "unterminated`}); err == nil {
		t.Fatal("expected error for unterminated quote")
	}
	if _, err := m.Call(ctx, conn, "cmd", map[string]any{}); err == nil {
		t.Fatal("expected error for missing command/args")
	}
	if _, err := m.Call(ctx, conn, "cmd", map[string]any{"args": float64(1)}); err == nil {
		t.Fatal("expected error for non-array args")
	}
}

func TestRedisKeysAndGet(t *testing.T) {
	srv := startFakeRedis(t)
	srv.entries["hello"] = &fakeRedisEntry{typ: "string", str: "world"}
	srv.entries["user:1"] = &fakeRedisEntry{typ: "string", str: "neo"}
	srv.entries["hash1"] = &fakeRedisEntry{typ: "hash", hash: map[string]string{"a": "1", "b": "2"}}
	srv.entries["big"] = &fakeRedisEntry{typ: "string", str: strings.Repeat("x", redisValueMax+10)}
	m := NewManager()
	ctx := context.Background()
	conn := srv.conn(t, nil)

	res, err := m.Call(ctx, conn, "keys", map[string]any{"pattern": "*"})
	if err != nil {
		t.Fatalf("keys: %v", err)
	}
	keys, ok := res.Data["keys"].([]redisKeyInfo)
	if !ok {
		t.Fatalf("keys type = %T", res.Data["keys"])
	}
	if len(keys) != 4 {
		t.Fatalf("keys len = %d, want 4", len(keys))
	}
	found := map[string]redisKeyInfo{}
	for _, k := range keys {
		found[k.Key] = k
	}
	if e := found["hello"]; e.Type != "string" || e.TTL != 100 || e.Size != 42 {
		t.Fatalf("hello entry = %+v", e)
	}
	// Ensure JSON field names match the contract.
	raw, err := json.Marshal(keys[0])
	if err != nil {
		t.Fatalf("marshal key entry: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("unmarshal key entry: %v", err)
	}
	for _, field := range []string{"key", "type", "ttl", "size"} {
		if _, ok := obj[field]; !ok {
			t.Fatalf("key entry JSON missing %q: %s", field, raw)
		}
	}

	res, err = m.Call(ctx, conn, "keys", map[string]any{"pattern": "user:*"})
	if err != nil {
		t.Fatalf("keys pattern: %v", err)
	}
	keys = res.Data["keys"].([]redisKeyInfo)
	if len(keys) != 1 || keys[0].Key != "user:1" {
		t.Fatalf("pattern keys = %+v", keys)
	}

	res, err = m.Call(ctx, conn, "get", map[string]any{"key": "hello"})
	if err != nil {
		t.Fatalf("get hello: %v", err)
	}
	if res.Data["key"] != "hello" || res.Data["type"] != "string" || res.Data["ttl"] != int64(100) || res.Data["value"] != "world" {
		t.Fatalf("get hello = %+v", res.Data)
	}

	res, err = m.Call(ctx, conn, "get", map[string]any{"key": "hash1"})
	if err != nil {
		t.Fatalf("get hash1: %v", err)
	}
	if res.Data["type"] != "hash" || res.Data["value"] != `{"a":"1","b":"2"}` {
		t.Fatalf("get hash1 = %+v", res.Data)
	}

	res, err = m.Call(ctx, conn, "get", map[string]any{"key": "big"})
	if err != nil {
		t.Fatalf("get big: %v", err)
	}
	if v, _ := res.Data["value"].(string); len(v) != redisValueMax {
		t.Fatalf("big value len = %d, want %d", len(v), redisValueMax)
	}

	if _, err := m.Call(ctx, conn, "get", map[string]any{"key": "missing"}); err == nil {
		t.Fatal("expected error for missing key")
	}
	if _, err := m.Call(ctx, conn, "get", map[string]any{}); err == nil {
		t.Fatal("expected error for missing key param")
	}
	if _, err := m.Call(ctx, conn, "unknown-op", nil); err == nil {
		t.Fatal("expected error for unknown op")
	}
}

func TestRedisKeysWhenMemoryUsageUnavailable(t *testing.T) {
	srv := startFakeRedis(t)
	srv.memoryErr = true
	srv.entries["k"] = &fakeRedisEntry{typ: "string", str: "v"}
	m := NewManager()
	res, err := m.Call(context.Background(), srv.conn(t, nil), "keys", nil)
	if err != nil {
		t.Fatalf("keys: %v", err)
	}
	keys := res.Data["keys"].([]redisKeyInfo)
	if len(keys) != 1 || keys[0].Size != 0 {
		t.Fatalf("keys = %+v", keys)
	}
}

func TestRedisDisabled(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().(*net.TCPAddr)
	_ = ln.Close()
	m := NewManager()
	conn := model.ServiceConn{Type: "redis", Host: "127.0.0.1", Port: addr.Port}
	if _, err := m.Call(context.Background(), conn, "ping", nil); err == nil {
		t.Fatal("expected error for closed port")
	}
	tr, err := m.Test(context.Background(), conn)
	if err != nil {
		t.Fatalf("Test returned go error: %v", err)
	}
	if tr.OK || tr.Message == "" {
		t.Fatalf("Test = %+v", tr)
	}
}
