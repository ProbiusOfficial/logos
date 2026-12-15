package services

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"logos/internal/model"
)

type fakeFTPNode struct {
	isDir bool
	data  []byte
}

type fakeFTPServer struct {
	ln     net.Listener
	mu     sync.Mutex
	nodes  map[string]*fakeFTPNode
	user   string
	pass   string
	logins int
}

func startFakeFTP(t *testing.T) *fakeFTPServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s := &fakeFTPServer{
		ln:    ln,
		user:  "ftp",
		pass:  "ftppass",
		nodes: map[string]*fakeFTPNode{},
	}
	s.nodes["/"] = &fakeFTPNode{isDir: true}
	s.nodes["/hello.txt"] = &fakeFTPNode{data: []byte("hello world")}
	s.nodes["/sub"] = &fakeFTPNode{isDir: true}
	s.nodes["/sub/inner.txt"] = &fakeFTPNode{data: []byte("inner")}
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

func (s *fakeFTPServer) conn(t *testing.T) model.ServiceConn {
	t.Helper()
	host, portStr, err := net.SplitHostPort(s.ln.Addr().String())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	port, _ := strconv.Atoi(portStr)
	return model.ServiceConn{Type: "ftp", Host: host, Port: port, Username: s.user, Password: s.pass}
}

func (s *fakeFTPServer) handle(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	reply := func(line string) {
		_, _ = io.WriteString(c, line+"\r\n")
	}
	reply("220 fake ftp ready")
	cwd := "/"
	logged := false
	pendingUser := ""
	var dataLn net.Listener

	closeDataLn := func() {
		if dataLn != nil {
			_ = dataLn.Close()
			dataLn = nil
		}
	}
	defer closeDataLn()

	openDataLn := func() (int, error) {
		closeDataLn()
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return 0, err
		}
		dataLn = ln
		return ln.Addr().(*net.TCPAddr).Port, nil
	}
	// acceptData accepts the pending passive data connection if one was opened.
	acceptData := func() net.Conn {
		if dataLn == nil {
			return nil
		}
		dc, err := dataLn.Accept()
		_ = dataLn.Close()
		dataLn = nil
		if err != nil {
			return nil
		}
		return dc
	}

	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		cmd, arg := line, ""
		if i := strings.IndexByte(line, ' '); i >= 0 {
			cmd = line[:i]
			arg = strings.TrimSpace(line[i+1:])
		}
		cmd = strings.ToUpper(cmd)

		if cmd == "USER" {
			pendingUser = arg
			reply("331 Password required")
			continue
		}
		if cmd == "PASS" {
			if pendingUser == s.user && arg == s.pass {
				logged = true
				s.mu.Lock()
				s.logins++
				s.mu.Unlock()
				reply("230 Logged in")
			} else {
				reply("530 Login incorrect")
			}
			continue
		}
		if cmd == "QUIT" {
			reply("221 Bye")
			return
		}
		if cmd == "NOOP" {
			reply("200 OK")
			continue
		}
		if !logged && cmd != "FEAT" {
			reply("530 Please login with USER and PASS")
			continue
		}

		switch cmd {
		case "FEAT":
			reply("211 End")
		case "TYPE":
			reply("200 Type set")
		case "PWD":
			reply(fmt.Sprintf("257 \"%s\" is current directory", cwd))
		case "CWD":
			p := resolveFTPPath(cwd, arg)
			s.mu.Lock()
			n := s.nodes[p]
			s.mu.Unlock()
			if n == nil || !n.isDir {
				reply("550 No such directory")
			} else {
				cwd = p
				reply("250 Directory changed")
			}
		case "CDUP":
			if cwd != "/" {
				cwd = path.Dir(cwd)
			}
			reply("250 Directory changed")
		case "EPSV":
			port, err := openDataLn()
			if err != nil {
				reply("425 Cannot open data connection")
				continue
			}
			reply(fmt.Sprintf("229 Entering Extended Passive Mode (|||%d|)", port))
		case "LIST":
			p := cwd
			if arg != "" {
				p = resolveFTPPath(cwd, arg)
			}
			s.mu.Lock()
			n := s.nodes[p]
			names := make([]string, 0, 8)
			lines := make([]string, 0, 8)
			if n != nil && n.isDir {
				for np, nn := range s.nodes {
					if np == "/" || np == p {
						continue
					}
					if path.Dir(np) != p {
						continue
					}
					names = append(names, path.Base(np))
					if nn.isDir {
						lines = append(lines, fmt.Sprintf("drwxr-xr-x 1 ftp ftp 0 Dec 15 10:00 %s", path.Base(np)))
					} else {
						lines = append(lines, fmt.Sprintf("-rw-r--r-- 1 ftp ftp %d Dec 15 10:00 %s", len(nn.data), path.Base(np)))
					}
				}
			}
			s.mu.Unlock()
			if n == nil || !n.isDir {
				reply("550 Not a directory")
				continue
			}
			// Keep output deterministic matching sorted names.
			type kv struct{ name, line string }
			pairs := make([]kv, len(lines))
			for i := range lines {
				pairs[i] = kv{names[i], lines[i]}
			}
			sort.Slice(pairs, func(i, j int) bool { return pairs[i].name < pairs[j].name })
			dc := acceptData()
			if dc == nil {
				reply("425 No data connection")
				continue
			}
			reply("150 Opening data connection")
			for _, p := range pairs {
				_, _ = io.WriteString(dc, p.line+"\r\n")
			}
			_ = dc.Close()
			reply("226 Transfer complete")
		case "RETR":
			p := resolveFTPPath(cwd, arg)
			s.mu.Lock()
			n := s.nodes[p]
			var data []byte
			ok := n != nil && !n.isDir
			if ok {
				data = append([]byte(nil), n.data...)
			}
			s.mu.Unlock()
			if !ok {
				closeDataLn()
				reply("550 Not found")
				continue
			}
			dc := acceptData()
			if dc == nil {
				reply("425 No data connection")
				continue
			}
			reply("150 Opening data connection")
			_, _ = dc.Write(data)
			_ = dc.Close()
			reply("226 Transfer complete")
		case "STOR":
			p := resolveFTPPath(cwd, arg)
			dc := acceptData()
			if dc == nil {
				reply("425 No data connection")
				continue
			}
			reply("150 Ok to send data")
			data, _ := io.ReadAll(dc)
			_ = dc.Close()
			s.mu.Lock()
			s.nodes[p] = &fakeFTPNode{data: data}
			s.mu.Unlock()
			reply("226 Transfer complete")
		case "DELE":
			p := resolveFTPPath(cwd, arg)
			s.mu.Lock()
			n := s.nodes[p]
			if n != nil && !n.isDir {
				delete(s.nodes, p)
				s.mu.Unlock()
				reply("250 Deleted")
			} else {
				s.mu.Unlock()
				reply("550 Not found")
			}
		case "MKD":
			p := resolveFTPPath(cwd, arg)
			s.mu.Lock()
			s.nodes[p] = &fakeFTPNode{isDir: true}
			s.mu.Unlock()
			reply(fmt.Sprintf("257 \"%s\" created", p))
		case "RMD":
			p := resolveFTPPath(cwd, arg)
			s.mu.Lock()
			n := s.nodes[p]
			if n != nil && n.isDir && p != "/" {
				delete(s.nodes, p)
				s.mu.Unlock()
				reply("250 Removed")
			} else {
				s.mu.Unlock()
				reply("550 Not found")
			}
		default:
			reply("502 Command not implemented")
		}
	}
}

func TestFTPPwdAndLs(t *testing.T) {
	srv := startFakeFTP(t)
	m := NewManager()
	ctx := context.Background()
	conn := srv.conn(t)

	res, err := m.Call(ctx, conn, "pwd", nil)
	if err != nil {
		t.Fatalf("pwd: %v", err)
	}
	if res.Data["path"] != "/" {
		t.Fatalf("pwd path = %v", res.Data["path"])
	}

	res, err = m.Call(ctx, conn, "ls", map[string]any{"path": "/"})
	if err != nil {
		t.Fatalf("ls /: %v", err)
	}
	if res.Data["path"] != "/" {
		t.Fatalf("ls path = %v", res.Data["path"])
	}
	entries, ok := res.Data["entries"].([]model.FileEntry)
	if !ok {
		t.Fatalf("entries type = %T", res.Data["entries"])
	}
	byName := map[string]model.FileEntry{}
	for _, e := range entries {
		byName[e.Name] = e
	}
	hello, ok := byName["hello.txt"]
	if !ok {
		t.Fatalf("missing hello.txt in %+v", entries)
	}
	if hello.Type != "file" || hello.Size != 11 || hello.Path != "/hello.txt" || hello.ModTime == "" {
		t.Fatalf("hello entry = %+v", hello)
	}
	sub, ok := byName["sub"]
	if !ok {
		t.Fatalf("missing sub dir in %+v", entries)
	}
	if sub.Type != "dir" || sub.Path != "/sub" {
		t.Fatalf("sub entry = %+v", sub)
	}

	res, err = m.Call(ctx, conn, "ls", map[string]any{"path": "sub"})
	if err != nil {
		t.Fatalf("ls sub: %v", err)
	}
	if res.Data["path"] != "/sub" {
		t.Fatalf("ls sub path = %v", res.Data["path"])
	}
	entries = res.Data["entries"].([]model.FileEntry)
	if len(entries) != 1 || entries[0].Name != "inner.txt" || entries[0].Path != "/sub/inner.txt" {
		t.Fatalf("ls sub entries = %+v", entries)
	}
}

func TestFTPReadWriteDeleteMkdir(t *testing.T) {
	srv := startFakeFTP(t)
	m := NewManager()
	ctx := context.Background()
	conn := srv.conn(t)

	// text read
	res, err := m.Call(ctx, conn, "read", map[string]any{"path": "/hello.txt"})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if res.Data["content"] != "hello world" || res.Data["base64"] != false || res.Data["size"] != 11 {
		t.Fatalf("read = %+v", res.Data)
	}
	if res.Data["sha256"] != sha256Hex([]byte("hello world")) {
		t.Fatalf("sha256 = %v", res.Data["sha256"])
	}

	// truncation via maxBytes
	res, err = m.Call(ctx, conn, "read", map[string]any{"path": "/hello.txt", "maxBytes": float64(5)})
	if err != nil {
		t.Fatalf("read maxBytes: %v", err)
	}
	if res.Data["content"] != "hello" || res.Data["size"] != 5 {
		t.Fatalf("read truncated = %+v", res.Data)
	}

	// text write + read back
	res, err = m.Call(ctx, conn, "write", map[string]any{"path": "/new.txt", "content": "abc"})
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if res.Data["written"] != 3 {
		t.Fatalf("written = %v", res.Data["written"])
	}
	res, err = m.Call(ctx, conn, "read", map[string]any{"path": "/new.txt"})
	if err != nil {
		t.Fatalf("read new.txt: %v", err)
	}
	if res.Data["content"] != "abc" {
		t.Fatalf("new.txt content = %v", res.Data["content"])
	}

	// binary write (base64) + read back as base64
	raw := []byte{0x00, 0x01, 0xff, 0x10}
	b64 := base64.StdEncoding.EncodeToString(raw)
	res, err = m.Call(ctx, conn, "write", map[string]any{"path": "/bin.dat", "content": b64, "base64": true})
	if err != nil {
		t.Fatalf("write binary: %v", err)
	}
	if res.Data["written"] != len(raw) {
		t.Fatalf("written binary = %v", res.Data["written"])
	}
	res, err = m.Call(ctx, conn, "read", map[string]any{"path": "/bin.dat"})
	if err != nil {
		t.Fatalf("read binary: %v", err)
	}
	if res.Data["base64"] != true || res.Data["content"] != b64 || res.Data["size"] != len(raw) {
		t.Fatalf("read binary = %+v", res.Data)
	}

	// mkdir + verify listing
	if _, err = m.Call(ctx, conn, "mkdir", map[string]any{"path": "/newdir"}); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	res, err = m.Call(ctx, conn, "ls", map[string]any{"path": "/"})
	if err != nil {
		t.Fatalf("ls after mkdir: %v", err)
	}
	foundDir := false
	for _, e := range res.Data["entries"].([]model.FileEntry) {
		if e.Name == "newdir" && e.Type == "dir" {
			foundDir = true
		}
	}
	if !foundDir {
		t.Fatalf("newdir not listed: %+v", res.Data["entries"])
	}

	// delete file
	if _, err = m.Call(ctx, conn, "delete", map[string]any{"path": "/new.txt"}); err != nil {
		t.Fatalf("delete file: %v", err)
	}
	if _, err = m.Call(ctx, conn, "read", map[string]any{"path": "/new.txt"}); err == nil {
		t.Fatal("expected read error after delete")
	}

	// delete directory (falls back from DELE to RemoveDirRecur)
	if _, err = m.Call(ctx, conn, "delete", map[string]any{"path": "/newdir"}); err != nil {
		t.Fatalf("delete dir: %v", err)
	}
	res, err = m.Call(ctx, conn, "ls", map[string]any{"path": "/"})
	if err != nil {
		t.Fatalf("ls after rmdir: %v", err)
	}
	for _, e := range res.Data["entries"].([]model.FileEntry) {
		if e.Name == "newdir" {
			t.Fatalf("newdir still listed after delete: %+v", e)
		}
	}
}

func TestFTPParamValidation(t *testing.T) {
	srv := startFakeFTP(t)
	m := NewManager()
	ctx := context.Background()
	conn := srv.conn(t)

	for _, op := range []string{"read", "write", "delete", "mkdir"} {
		if _, err := m.Call(ctx, conn, op, map[string]any{}); err == nil {
			t.Fatalf("%s without path should fail", op)
		}
		if _, err := m.Call(ctx, conn, op, map[string]any{"path": "  "}); err == nil {
			t.Fatalf("%s with blank path should fail", op)
		}
	}
	if _, err := m.Call(ctx, conn, "write", map[string]any{"path": "/x", "content": "!!!notbase64", "base64": true}); err == nil {
		t.Fatal("invalid base64 should fail")
	}
	if _, err := m.Call(ctx, conn, "bogus", nil); err == nil {
		t.Fatal("unknown op should fail")
	}
}

func TestFTPTestConnection(t *testing.T) {
	srv := startFakeFTP(t)
	m := NewManager()
	ctx := context.Background()
	conn := srv.conn(t)

	tr, err := m.Test(ctx, conn)
	if err != nil {
		t.Fatalf("Test go error: %v", err)
	}
	if !tr.OK || tr.Message != "ftp login ok" {
		t.Fatalf("Test = %+v", tr)
	}

	bad := conn
	bad.Password = "wrong"
	if _, err := m.Call(ctx, bad, "pwd", nil); err == nil {
		t.Fatal("expected pwd error with wrong password")
	}
	tr, err = m.Test(ctx, bad)
	if err != nil {
		t.Fatalf("Test go error: %v", err)
	}
	if tr.OK || !strings.Contains(tr.Message, "登录") {
		t.Fatalf("Test wrong password = %+v", tr)
	}

	if _, err := m.Call(ctx, conn, "ping", nil); err != nil {
		t.Fatalf("ping: %v", err)
	}
}
