package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"logos/internal/model"
)

type fakeStableFS struct {
	mu    sync.Mutex
	files map[string][]byte
	dirs  map[string]bool
}

func newFakeStableFS() *fakeStableFS {
	return &fakeStableFS{
		files: map[string][]byte{},
		dirs:  map[string]bool{"/": true, "/dir": true},
	}
}

func fakePathParent(p string) string {
	p = strings.TrimRight(strings.ReplaceAll(p, `\`, "/"), "/")
	i := strings.LastIndex(p, "/")
	if i <= 0 {
		return "/"
	}
	return p[:i]
}

func fakePathBase(p string) string {
	p = strings.TrimRight(strings.ReplaceAll(p, `\`, "/"), "/")
	i := strings.LastIndex(p, "/")
	if i < 0 {
		return p
	}
	return p[i+1:]
}

func (f *fakeStableFS) handle(req stableFileRequest) stableFileResponse {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch req.Op {
	case "list":
		p := req.Path
		if p == "" || p == "." {
			p = "/"
		}
		p = strings.TrimRight(p, "/")
		if p == "" {
			p = "/"
		}
		if !f.dirs[p] {
			return stableFileResponse{OK: false, Error: "目录不存在: " + p}
		}
		entries := []model.FileEntry{}
		for path, data := range f.files {
			if fakePathParent(path) == p {
				entries = append(entries, model.FileEntry{
					Name: fakePathBase(path), Path: path, Type: "file", Size: int64(len(data)), Perm: "644", ModTime: "2026-01-01 00:00",
				})
			}
		}
		for d := range f.dirs {
			if d == p || d == "/" {
				continue
			}
			if fakePathParent(d) == p {
				entries = append(entries, model.FileEntry{
					Name: fakePathBase(d), Path: d, Type: "dir", Perm: "755", ModTime: "2026-01-01 00:00",
				})
			}
		}
		return stableFileResponse{OK: true, Entries: entries}
	case "read":
		data, ok := f.files[req.Path]
		if !ok {
			return stableFileResponse{OK: false, Error: "文件不存在: " + req.Path}
		}
		off := int(req.Offset)
		if off < 0 {
			off = 0
		}
		if off > len(data) {
			off = len(data)
		}
		lim := req.Limit
		if lim <= 0 {
			lim = 262144
		}
		end := off + lim
		if end > len(data) {
			end = len(data)
		}
		chunk := data[off:end]
		return stableFileResponse{
			OK: true, Data: base64.StdEncoding.EncodeToString(chunk), Offset: int64(end), Size: int64(len(data)), EOF: end >= len(data),
		}
	case "write":
		chunk, err := base64.StdEncoding.DecodeString(req.Data)
		if err != nil {
			return stableFileResponse{OK: false, Error: "bad base64"}
		}
		off := int(req.Offset)
		var cur []byte
		if !req.First {
			cur = f.files[req.Path]
		}
		need := off + len(chunk)
		buf := make([]byte, need)
		copy(buf, cur)
		copy(buf[off:], chunk)
		f.files[req.Path] = buf
		return stableFileResponse{OK: true, Written: int64(len(chunk))}
	case "delete":
		if _, ok := f.files[req.Path]; ok {
			delete(f.files, req.Path)
			return stableFileResponse{OK: true}
		}
		if f.dirs[req.Path] {
			delete(f.dirs, req.Path)
			return stableFileResponse{OK: true}
		}
		return stableFileResponse{OK: false, Error: "路径不存在: " + req.Path}
	case "mkdir":
		f.dirs[req.Path] = true
		return stableFileResponse{OK: true}
	case "rename":
		data, ok := f.files[req.From]
		if !ok {
			return stableFileResponse{OK: false, Error: "源路径不存在: " + req.From}
		}
		f.files[req.To] = data
		delete(f.files, req.From)
		return stableFileResponse{OK: true}
	default:
		return stableFileResponse{OK: false, Error: "unknown op"}
	}
}

func fakeFrame(id string, resp stableFileResponse) []byte {
	raw, _ := json.Marshal(resp)
	return []byte("\x00LGSFRSP:" + id + ":" + base64.StdEncoding.EncodeToString(raw) + "\n")
}

func prepareStableSession(t *testing.T, c *Core, sid string) model.Session {
	t.Helper()
	cur, err := c.getSession(sid)
	if err != nil {
		t.Fatalf("getSession %s: %v", sid, err)
	}
	if cur.Extra == nil {
		cur.Extra = map[string]string{}
	}
	cur.Extra["agentProto"] = "3"
	cur.Extra["fileEnabled"] = "1"
	cur.Capabilities = stableCapsWithFiles(cur.Capabilities, true)
	saved, err := c.SaveSession(cur)
	if err != nil {
		t.Fatalf("SaveSession annotate: %v", err)
	}
	return saved
}

func TestStableFilesTCPRoundTrip(t *testing.T) {
	c := newCoreForTest(t, "headless", false)
	fs := newFakeStableFS()
	fs.files["/dir/a.txt"] = []byte("hello stable")
	fs.files["/dir/b.bin"] = bytes.Repeat([]byte{0x00, 0xff, 'Z'}, 40)

	token := "tok1234"
	srv, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	go func() {
		conn, err := srv.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = conn.Write([]byte("LGS_STABLE:" + token + "\n"))
		_, _ = conn.Write([]byte("boot> "))
		prefix := []byte("\x00LGSFILE:")
		var buf []byte
		tmp := make([]byte, 4096)
		for {
			n, err := conn.Read(tmp)
			if n > 0 {
				buf = append(buf, tmp[:n]...)
				for len(buf) > 0 {
					if buf[0] != 0 {
						if idx := bytes.IndexByte(buf, 0); idx >= 0 {
							buf = buf[idx:]
							continue
						}
						buf = nil
						break
					}
					if len(buf) < len(prefix) {
						if bytes.HasPrefix(prefix, buf) {
							break
						}
						buf = buf[1:]
						continue
					}
					if !bytes.HasPrefix(buf, prefix) {
						buf = buf[1:]
						continue
					}
					nl := bytes.IndexByte(buf, '\n')
					if nl < 0 {
						break
					}
					line := string(buf[len(prefix):nl])
					buf = buf[nl+1:]
					sep := strings.IndexByte(line, ':')
					if sep <= 0 {
						continue
					}
					id := line[:sep]
					raw, derr := base64.StdEncoding.DecodeString(line[sep+1:])
					if derr != nil {
						continue
					}
					var req stableFileRequest
					if json.Unmarshal(raw, &req) != nil {
						continue
					}
					frame := fakeFrame(id, fs.handle(req))
					cut := 5
					if cut > len(frame) {
						cut = len(frame)
					}
					_, _ = conn.Write(frame[:cut])
					if cut < len(frame) {
						_, _ = conn.Write(frame[cut:])
					}
				}
			}
			if err != nil {
				return
			}
		}
	}()

	var outMu sync.Mutex
	var outputs []string
	c.SetEmitter(func(ev model.Event) {
		if ev.Kind == "terminal" && ev.Action == "output" {
			if out, ok := ev.Data["output"].(string); ok {
				outMu.Lock()
				outputs = append(outputs, out)
				outMu.Unlock()
			}
		}
	})

	cid, err := c.tunnels.DialConn(srv.Addr().String(), 2*time.Second, token)
	if err != nil {
		t.Fatalf("DialConn: %v", err)
	}
	t.Cleanup(func() { _ = c.tunnels.CloseConn(cid) })
	sess := prepareStableSession(t, c, "rev-"+cid)

	list, err := c.ListFiles(sess.ID, "/dir")
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("list entries = %+v", list)
	}
	fc, err := c.ReadFile(sess.ID, "/dir/a.txt")
	if err != nil || fc.Base64 || fc.Content != "hello stable" {
		t.Fatalf("ReadFile text = %+v, %v", fc, err)
	}
	big := make([]byte, 300*1024+17)
	for i := range big {
		big[i] = byte(i * 31)
	}
	if err := c.WriteFile(sess.ID, "/dir/new.bin", base64.StdEncoding.EncodeToString(big), true); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	gotBig, err := c.ReadFile(sess.ID, "/dir/new.bin")
	if err != nil {
		t.Fatalf("ReadFile big: %v", err)
	}
	if !gotBig.Base64 || gotBig.Size != int64(len(big)) {
		t.Fatalf("big meta = %+v", gotBig)
	}
	decoded, derr := base64.StdEncoding.DecodeString(gotBig.Content)
	if derr != nil || !bytes.Equal(decoded, big) {
		t.Fatalf("big content mismatch len=%d err=%v", len(decoded), derr)
	}
	if err := c.Mkdir(sess.ID, "/dir/sub"); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if err := c.RenameFile(sess.ID, "/dir/a.txt", "/dir/c.txt"); err != nil {
		t.Fatalf("RenameFile: %v", err)
	}
	if err := c.DeleteFile(sess.ID, "/dir/sub"); err != nil {
		t.Fatalf("DeleteFile: %v", err)
	}
	if err := c.DeleteFile(sess.ID, "/dir/c.txt"); err != nil {
		t.Fatalf("DeleteFile c.txt: %v", err)
	}

	if _, err := c.SetStableFiles(sess.ID, false); err != nil {
		t.Fatalf("SetStableFiles(false): %v", err)
	}
	if _, err := c.ListFiles(sess.ID, "/dir"); err == nil || !strings.Contains(err.Error(), "未开启") {
		t.Fatalf("ListFiles while disabled err = %v", err)
	}

	time.Sleep(30 * time.Millisecond)
	outMu.Lock()
	allOut := strings.Join(outputs, "")
	outMu.Unlock()
	if strings.Contains(allOut, "LGSFRSP") || strings.ContainsRune(allOut, 0) {
		t.Fatalf("file frame leaked into terminal output: %q", allOut)
	}
}

func TestStableFilesHTTPRoundTrip(t *testing.T) {
	c := newCoreForTest(t, "headless", false)
	fs := newFakeStableFS()
	fs.files["/dir/a.txt"] = []byte("http stable")

	var mu sync.Mutex
	var inBuf []byte
	var outBuf []byte
	prefix := []byte("\x00LGSFILE:")
	token := "httptok"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Lgs-Token") != token {
			http.Error(w, "bad token", http.StatusForbidden)
			return
		}
		op := r.URL.Query().Get("op")
		if op == "ping" {
			w.Header().Set("X-Lgs-Alive", "1")
			_, _ = w.Write([]byte("OK"))
			return
		}
		if op == "close" {
			_, _ = w.Write([]byte("OK"))
			return
		}
		if op != "io" {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		off, _ := strconv.Atoi(r.URL.Query().Get("off"))
		wait, _ := strconv.Atoi(r.URL.Query().Get("wait"))
		if wait <= 0 {
			wait = 80
		}
		mu.Lock()
		if len(body) > 0 {
			inBuf = append(inBuf, body...)
			for len(inBuf) > 0 {
				if inBuf[0] != 0 {
					if idx := bytes.IndexByte(inBuf, 0); idx >= 0 {
						inBuf = inBuf[idx:]
						continue
					}
					inBuf = nil
					break
				}
				if len(inBuf) < len(prefix) {
					break
				}
				if !bytes.HasPrefix(inBuf, prefix) {
					inBuf = inBuf[1:]
					continue
				}
				nl := bytes.IndexByte(inBuf, '\n')
				if nl < 0 {
					break
				}
				line := string(inBuf[len(prefix):nl])
				inBuf = inBuf[nl+1:]
				sep := strings.IndexByte(line, ':')
				if sep <= 0 {
					continue
				}
				raw, derr := base64.StdEncoding.DecodeString(line[sep+1:])
				if derr != nil {
					continue
				}
				var req stableFileRequest
				if json.Unmarshal(raw, &req) != nil {
					continue
				}
				outBuf = append(outBuf, []byte("tty ")...)
				outBuf = append(outBuf, fakeFrame(line[:sep], fs.handle(req))...)
			}
		}
		mu.Unlock()
		deadline := time.Now().Add(time.Duration(wait) * time.Millisecond)
		for {
			mu.Lock()
			if off < 0 {
				off = 0
			}
			if off > len(outBuf) {
				off = len(outBuf)
			}
			chunk := outBuf[off:]
			if len(chunk) > 65536 {
				chunk = chunk[:65536]
			}
			end := off + len(chunk)
			mu.Unlock()
			if len(chunk) > 0 || time.Now().After(deadline) {
				w.Header().Set("X-Lgs-Alive", "1")
				w.Header().Set("X-Lgs-Offset", strconv.Itoa(end))
				_, _ = w.Write(chunk)
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}))
	defer srv.Close()

	sess, err := c.SaveSession(model.Session{
		Kind: "bind", Lang: "shell", Name: "http-shell", URL: srv.URL + "/agent.php",
		Payload: "bind", State: "online", Capabilities: []string{"exec", "pty", "file"},
		Extra: map[string]string{
			"connId": "h1", "transport": "http", "shellType": "bind", "stableMode": "http",
			"agentProto": "3", "fileEnabled": "1",
		},
	})
	if err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	hc := newHTTPStableConn(c, "h1", sess.ID, srv.URL+"/agent.php", token)
	c.httpMu.Lock()
	c.httpConns["h1"] = hc
	c.httpMu.Unlock()
	go hc.run()

	list, err := c.ListFiles(sess.ID, "/dir")
	if err != nil {
		t.Fatalf("ListFiles HTTP: %v", err)
	}
	if len(list) != 1 || list[0].Name != "a.txt" {
		t.Fatalf("HTTP list = %+v", list)
	}
	fc, err := c.ReadFile(sess.ID, "/dir/a.txt")
	if err != nil || fc.Content != "http stable" {
		t.Fatalf("HTTP ReadFile = %+v, %v", fc, err)
	}
	big := bytes.Repeat([]byte("abcdef0123456789"), 9000) // ~144 KB binary-safe text
	if err := c.WriteFile(sess.ID, "/dir/big.bin", base64.StdEncoding.EncodeToString(big), true); err != nil {
		t.Fatalf("HTTP WriteFile: %v", err)
	}
	got, err := c.ReadFile(sess.ID, "/dir/big.bin")
	if err != nil || got.Size != int64(len(big)) {
		t.Fatalf("HTTP ReadFile big = size %d err=%v", got.Size, err)
	}
	dec := []byte(got.Content)
	if got.Base64 {
		dec, _ = base64.StdEncoding.DecodeString(got.Content)
	}
	if !bytes.Equal(dec, big) {
		t.Fatalf("HTTP big content mismatch")
	}
}

func TestSetStableFilesValidation(t *testing.T) {
	c := newCoreForTest(t, "headless", false)
	old, err := c.SaveSession(model.Session{
		Kind: "reverse", Lang: "shell", Name: "old", URL: "10.0.0.1:4444",
		Payload: "reverse", State: "online", Capabilities: []string{"exec", "pty"},
		Extra: map[string]string{"connId": "c1", "agentProto": "2", "shellType": "reverse"},
	})
	if err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	if _, err := c.SetStableFiles(old.ID, true); err == nil || !strings.Contains(err.Error(), "不支持") {
		t.Fatalf("proto 2 enable err = %v", err)
	}
	if _, err := c.SetStableFiles(old.ID, false); err != nil {
		t.Fatalf("proto 2 disable should be allowed: %v", err)
	}
	cur := findSession(t, c, old.ID)
	if cur.Extra == nil {
		cur.Extra = map[string]string{}
	}
	cur.Extra["agentProto"] = "3"
	if _, err := c.SaveSession(cur); err != nil {
		t.Fatalf("SaveSession proto3: %v", err)
	}
	on, err := c.SetStableFiles(old.ID, true)
	if err != nil {
		t.Fatalf("proto 3 enable: %v", err)
	}
	if on.Extra["fileEnabled"] != "1" || !strings.Contains(strings.Join(on.Capabilities, ","), "file") {
		t.Fatalf("enabled session = %+v", on)
	}
	off, err := c.SetStableFiles(old.ID, false)
	if err != nil {
		t.Fatalf("proto 3 disable: %v", err)
	}
	if _, ok := off.Extra["fileEnabled"]; ok || strings.Contains(strings.Join(off.Capabilities, ","), "file") {
		t.Fatalf("disabled session = %+v", off)
	}
	if len(off.Capabilities) != 2 || off.Capabilities[0] != "exec" || off.Capabilities[1] != "pty" {
		t.Fatalf("disabled caps = %v", off.Capabilities)
	}
	ws, err := c.SaveSession(model.Session{
		Kind: "webshell", Lang: "php", Name: "ws", URL: "http://10.0.0.1/shell.php",
		Payload: "mini_raw", Param: "lgs",
	})
	if err != nil {
		t.Fatalf("SaveSession ws: %v", err)
	}
	if _, err := c.SetStableFiles(ws.ID, true); err == nil {
		t.Fatal("SetStableFiles should reject webshell")
	}
}
