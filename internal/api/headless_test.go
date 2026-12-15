package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"logos/internal/model"
)

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen :0: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close temp listener: %v", err)
	}
	return addr
}

func testAssets() fstest.MapFS {
	return fstest.MapFS{
		"index.html":                  &fstest.MapFile{Data: []byte("<!doctype html><html><head><title>Logos</title></head><body>ok</body></html>")},
		"main.css":                    &fstest.MapFile{Data: []byte("body{color:#111}")},
		"main.js":                     &fstest.MapFile{Data: []byte("console.log('logos')")},
		"assets/brand/logos-mark.svg": &fstest.MapFile{Data: []byte("<svg xmlns='http://www.w3.org/2000/svg'></svg>")},
	}
}

func waitForServer(t *testing.T, base string, errCh <-chan error) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-errCh:
			t.Fatalf("ServeHeadless exited early: %v", err)
		default:
		}
		res, err := http.Get(base + "/")
		if err == nil {
			_ = res.Body.Close()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("headless server did not start at %s", base)
}

type invokeResp struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Error  string          `json:"error"`
}

func doInvoke(t *testing.T, client *http.Client, base, method string, args ...any) invokeResp {
	t.Helper()
	if args == nil {
		args = []any{}
	}
	body, err := json.Marshal(map[string]any{"method": method, "args": args})
	if err != nil {
		t.Fatalf("marshal invoke: %v", err)
	}
	res, err := client.Post(base+"/api/invoke", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST /api/invoke %s: %v", method, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("invoke %s status = %d", method, res.StatusCode)
	}
	var out invokeResp
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatalf("decode invoke %s: %v", method, err)
	}
	return out
}

func TestServeHeadlessStaticInvokeSSEAndRaw(t *testing.T) {
	dir := t.TempDir()
	core, err := NewCore(Options{DataDir: dir, Mode: "headless", Version: "0.1.0", SeedDemo: true})
	if err != nil {
		t.Fatalf("NewCore: %v", err)
	}
	addr := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- ServeHeadless(ctx, addr, testAssets(), core)
	}()
	base := "http://" + addr
	waitForServer(t, base, errCh)

	client := &http.Client{Timeout: 5 * time.Second}

	// --- Static files ---
	res, err := client.Get(base + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Type"), "text/html") ||
		res.Header.Get("Cache-Control") != "no-store" || !strings.Contains(string(body), "Logos") {
		t.Fatalf("bad index response: %d %v %q", res.StatusCode, res.Header, body)
	}
	for path, wantType := range map[string]string{
		"/main.css":                    "text/css",
		"/main.js":                     "javascript",
		"/assets/brand/logos-mark.svg": "image/svg+xml",
	} {
		res, err := client.Get(base + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
		if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Type"), wantType) {
			t.Fatalf("GET %s: status=%d type=%q", path, res.StatusCode, res.Header.Get("Content-Type"))
		}
		if res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("GET %s: missing no-store", path)
		}
	}
	// HEAD returns headers without a body.
	headReq, _ := http.NewRequest(http.MethodHead, base+"/main.js", nil)
	headRes, err := client.Do(headReq)
	if err != nil {
		t.Fatalf("HEAD /main.js: %v", err)
	}
	headBody, _ := io.ReadAll(headRes.Body)
	_ = headRes.Body.Close()
	if headRes.StatusCode != 200 || len(headBody) != 0 || headRes.ContentLength <= 0 {
		t.Fatalf("HEAD /main.js: status=%d body=%d cl=%d", headRes.StatusCode, len(headBody), headRes.ContentLength)
	}
	// Non-GET/HEAD is rejected; unknown files are 404.
	postRes, err := client.Post(base+"/main.js", "text/plain", strings.NewReader("x"))
	if err != nil {
		t.Fatalf("POST /main.js: %v", err)
	}
	_ = postRes.Body.Close()
	if postRes.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST /main.js status = %d, want 405", postRes.StatusCode)
	}
	notFound, err := client.Get(base + "/does-not-exist.js")
	if err != nil {
		t.Fatalf("GET missing: %v", err)
	}
	_ = notFound.Body.Close()
	if notFound.StatusCode != http.StatusNotFound {
		t.Fatalf("missing file status = %d, want 404", notFound.StatusCode)
	}

	// --- /api/invoke reflection dispatch ---
	boot := doInvoke(t, client, base, "Bootstrap")
	if !boot.OK {
		t.Fatalf("Bootstrap invoke failed: %+v", boot)
	}
	var bs model.Bootstrap
	if err := json.Unmarshal(boot.Result, &bs); err != nil {
		t.Fatalf("decode bootstrap: %v", err)
	}
	if bs.Version != "0.1.0" || bs.Mode != "headless" || bs.DataDir != dir || !reflect.DeepEqual(bs.Settings, model.DefaultSettings()) {
		t.Fatalf("unexpected bootstrap: %+v", bs)
	}

	sessionsResp := doInvoke(t, client, base, "ListSessions")
	if !sessionsResp.OK {
		t.Fatalf("ListSessions failed: %+v", sessionsResp)
	}
	var sessions []model.Session
	if err := json.Unmarshal(sessionsResp.Result, &sessions); err != nil || len(sessions) != 4 {
		t.Fatalf("ListSessions len=%d err=%v", len(sessions), err)
	}

	saved := doInvoke(t, client, base, "SaveSession", map[string]any{
		"name": "via-http", "url": "http://127.0.0.1:1/x.php", "password": "http-pw",
	})
	if !saved.OK {
		t.Fatalf("SaveSession invoke failed: %+v", saved)
	}
	var savedSess model.Session
	if err := json.Unmarshal(saved.Result, &savedSess); err != nil || !strings.HasPrefix(savedSess.ID, "s-") || savedSess.Password != "http-pw" {
		t.Fatalf("unexpected saved session: %+v err=%v", savedSess, err)
	}
	sessionsResp = doInvoke(t, client, base, "ListSessions")
	if err := json.Unmarshal(sessionsResp.Result, &sessions); err != nil || len(sessions) != 5 {
		t.Fatalf("ListSessions after save len=%d err=%v", len(sessions), err)
	}

	if got := doInvoke(t, client, base, "NoSuchMethod"); got.OK || !strings.Contains(got.Error, "method not found") {
		t.Fatalf("missing method response: %+v", got)
	}
	if got := doInvoke(t, client, base, "Exec", "s-web01"); got.OK || !strings.Contains(got.Error, "expects 2") {
		t.Fatalf("missing arg response: %+v", got)
	}
	if got := doInvoke(t, client, base, "Exec", 123, "id"); got.OK || !strings.Contains(got.Error, "argument 1") {
		t.Fatalf("bad arg type response: %+v", got)
	}
	if got := doInvoke(t, client, base, "DeleteSession", "nope"); got.OK || !strings.Contains(got.Error, "session not found") {
		t.Fatalf("delete missing response: %+v", got)
	}
	badRes, err := client.Post(base+"/api/invoke", "application/json", strings.NewReader("{bad"))
	if err != nil {
		t.Fatalf("bad invoke request: %v", err)
	}
	var bad invokeResp
	_ = json.NewDecoder(badRes.Body).Decode(&bad)
	_ = badRes.Body.Close()
	if badRes.StatusCode != 200 || bad.OK || !strings.Contains(bad.Error, "invalid request body") {
		t.Fatalf("bad body response: status=%d %+v", badRes.StatusCode, bad)
	}

	// --- SSE /api/events ---
	sseCtx, sseCancel := context.WithCancel(context.Background())
	defer sseCancel()
	_ = time.AfterFunc(5*time.Second, sseCancel)
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, base+"/api/events", nil)
	sseClient := &http.Client{}
	sseRes, err := sseClient.Do(sseReq)
	if err != nil {
		t.Fatalf("GET /api/events: %v", err)
	}
	if sseRes.StatusCode != 200 || !strings.HasPrefix(sseRes.Header.Get("Content-Type"), "text/event-stream") {
		_ = sseRes.Body.Close()
		t.Fatalf("bad SSE response: status=%d type=%q", sseRes.StatusCode, sseRes.Header.Get("Content-Type"))
	}
	// Enable RAW and trigger four real actions after subscription is
	// established; four raw events must arrive as data: JSON lines.
	sseRaw, err := core.SetRawEnabled(true)
	if err != nil || !sseRaw.Enabled || len(sseRaw.Token) != 32 {
		t.Fatalf("SetRawEnabled for SSE: %+v err=%v", sseRaw, err)
	}
	rawBodies := []string{
		`{"action":"health","params":{}}`,
		`{"action":"session.list","params":{}}`,
		`{"action":"tunnel.list","params":{}}`,
		`{"action":"plugin.list","params":{}}`,
	}
	for _, rb := range rawBodies {
		req, _ := http.NewRequest(http.MethodPost, base+"/raw", strings.NewReader(rb))
		req.Header.Set("Authorization", "Bearer "+sseRaw.Token)
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			t.Fatalf("trigger raw event: %v", err)
		}
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("trigger raw event status = %d, want 200", res.StatusCode)
		}
	}
	sc := bufio.NewScanner(sseRes.Body)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	var sseEvents []model.Event
	for len(sseEvents) < 4 && sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var evt model.Event
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &evt); err != nil {
			t.Fatalf("SSE payload not JSON: %v (%q)", err, line)
		}
		sseEvents = append(sseEvents, evt)
	}
	_ = sseRes.Body.Close()
	if len(sseEvents) != 4 {
		t.Fatalf("SSE events = %d, want 4 (scan err: %v)", len(sseEvents), sc.Err())
	}
	wantActions := []string{"health", "session.list", "tunnel.list", "plugin.list"}
	for i, evt := range sseEvents {
		if evt.Kind != "raw" || !evt.OK || evt.Action != wantActions[i] || evt.TS == 0 || evt.Seq < 1 {
			t.Fatalf("SSE event %d unexpected: %+v", i, evt)
		}
		if i > 0 && evt.Seq != sseEvents[i-1].Seq+1 {
			t.Fatalf("SSE seq not contiguous: %+v then %+v", sseEvents[i-1], evt)
		}
	}
	if _, err := core.SetRawEnabled(false); err != nil {
		t.Fatalf("SetRawEnabled(false) after SSE: %v", err)
	}

	// --- /raw on the shared headless port ---
	rawHealth := `{"action":"health","params":{},"intent":null}`
	res, err = client.Post(base+"/raw", "application/json", strings.NewReader(rawHealth))
	if err != nil {
		t.Fatalf("POST /raw disabled: %v", err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("disabled /raw status = %d, want 403", res.StatusCode)
	}

	enabled := doInvoke(t, client, base, "SetRawEnabled", true)
	if !enabled.OK {
		t.Fatalf("SetRawEnabled invoke failed: %+v", enabled)
	}
	var rawInfo model.RawInfo
	if err := json.Unmarshal(enabled.Result, &rawInfo); err != nil || !rawInfo.Enabled || len(rawInfo.Token) != 32 {
		t.Fatalf("unexpected raw info from invoke: %+v err=%v", rawInfo, err)
	}

	req, _ := http.NewRequest(http.MethodPost, base+"/raw", strings.NewReader(rawHealth))
	req.Header.Set("Authorization", "Bearer "+rawInfo.Token)
	res, err = client.Do(req)
	if err != nil {
		t.Fatalf("POST /raw enabled: %v", err)
	}
	var rawOut rawResp
	_ = json.NewDecoder(res.Body).Decode(&rawOut)
	_ = res.Body.Close()
	if res.StatusCode != 200 || !rawOut.OK || rawOut.Action != "health" {
		t.Fatalf("enabled /raw health failed: status=%d resp=%+v", res.StatusCode, rawOut)
	}
	// Wrong token on the shared port.
	req, _ = http.NewRequest(http.MethodPost, base+"/raw", strings.NewReader(rawHealth))
	req.Header.Set("Authorization", "Bearer bad")
	res, err = client.Do(req)
	if err != nil {
		t.Fatalf("POST /raw bad token: %v", err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad token status = %d, want 401", res.StatusCode)
	}
	// GET /raw is 405.
	getRaw, err := client.Get(base + "/raw")
	if err != nil {
		t.Fatalf("GET /raw: %v", err)
	}
	_ = getRaw.Body.Close()
	if getRaw.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /raw status = %d, want 405", getRaw.StatusCode)
	}

	// Audit trail exists and records the AI rows written through /raw.
	auditData, err := os.ReadFile(filepath.Join(dir, "run", "audit.jsonl"))
	if err != nil {
		t.Fatalf("read audit: %v", err)
	}
	if !strings.Contains(string(auditData), `"actor":"ai"`) {
		t.Fatalf("headless raw audit missing: %s", auditData)
	}

	// Shutdown via context cancellation.
	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("ServeHeadless returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ServeHeadless did not stop after context cancel")
	}
	if info := core.GetRawInfo(); info.Enabled {
		t.Fatalf("Shutdown should disable raw info: %+v", info)
	}
}

func TestServeHeadlessBindFailure(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("occupy: %v", err)
	}
	defer occupied.Close()

	core, err := NewCore(Options{DataDir: t.TempDir(), Mode: "headless", Version: "0.1.0"})
	if err != nil {
		t.Fatalf("NewCore: %v", err)
	}
	err = ServeHeadless(context.Background(), occupied.Addr().String(), testAssets(), core)
	if err == nil {
		t.Fatal("ServeHeadless on an occupied port should return an error")
	}
	if !strings.Contains(err.Error(), "listen") {
		t.Fatalf("unexpected bind error: %v", err)
	}
}
