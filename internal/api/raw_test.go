package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"logos/internal/model"
	"logos/internal/store"
)

type rawResp struct {
	OK     bool            `json:"ok"`
	Action string          `json:"action"`
	Result json.RawMessage `json:"result"`
	Error  string          `json:"error"`
}

func doRaw(t *testing.T, h http.Handler, method, path, auth, body string) (*httptest.ResponseRecorder, rawResp) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	var resp rawResp
	if rr.Body.Len() > 0 {
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
			t.Fatalf("raw response not JSON (status %d): %v body=%q", rr.Code, err, rr.Body.String())
		}
	}
	return rr, resp
}

func TestRawAuthActionsAuditAndEvents(t *testing.T) {
	c := newCoreForTest(t, "headless", true)
	h := c.RawHandler()

	// Local-only fixtures: a JSP session is rejected by the payload adapter
	// before any network I/O, and the service points at a closed loopback port.
	jspSess, err := c.SaveSession(model.Session{Name: "web-jsp", URL: "http://127.0.0.1:1/shell.jsp", Lang: "jsp", Payload: "jsp_raw"})
	if err != nil {
		t.Fatalf("SaveSession jsp: %v", err)
	}
	localSvc, err := c.SaveService(model.ServiceConn{Name: "local-redis", Type: "redis", Host: "127.0.0.1", Port: 1, Password: "topsecret"})
	if err != nil {
		t.Fatalf("SaveService local: %v", err)
	}
	// {tunnel work is created later on ephemeral/invalid ports}

	var events []model.Event
	c.SetEmitter(func(evt model.Event) { events = append(events, evt) })

	healthBody := `{"action":"health","params":{},"intent":null}`
	if rr, resp := doRaw(t, h, http.MethodPost, "/raw", "", healthBody); rr.Code != http.StatusForbidden || resp.OK {
		t.Fatalf("disabled raw should 403: code=%d resp=%+v body=%s", rr.Code, resp, rr.Body.String())
	}
	if len(events) != 0 {
		t.Fatalf("disabled attempt should not emit: %+v", events)
	}

	info, err := c.SetRawEnabled(true)
	if err != nil {
		t.Fatalf("SetRawEnabled: %v", err)
	}
	if !info.Enabled || len(info.Token) != 32 {
		t.Fatalf("unexpected raw info: %+v", info)
	}
	bearer := "Bearer " + info.Token

	// Method / auth / parse errors.
	if rr, resp := doRaw(t, h, http.MethodGet, "/raw", bearer, ""); rr.Code != http.StatusMethodNotAllowed || resp.OK {
		t.Fatalf("GET /raw should 405: %d %s", rr.Code, rr.Body.String())
	}
	if rr, _ := doRaw(t, h, http.MethodPost, "/raw", "", healthBody); rr.Code != http.StatusUnauthorized {
		t.Fatalf("missing auth should 401, got %d", rr.Code)
	}
	if rr, _ := doRaw(t, h, http.MethodPost, "/raw", "Bearer wrong-token", healthBody); rr.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token should 401, got %d", rr.Code)
	}
	if rr, _ := doRaw(t, h, http.MethodPost, "/raw", "Basic "+info.Token, healthBody); rr.Code != http.StatusUnauthorized {
		t.Fatalf("non-bearer auth should 401, got %d", rr.Code)
	}
	if rr, resp := doRaw(t, h, http.MethodPost, "/raw", bearer, "{bad json"); rr.Code != http.StatusBadRequest || resp.OK {
		t.Fatalf("bad JSON should 400: %d %s", rr.Code, rr.Body.String())
	}
	if rr, resp := doRaw(t, h, http.MethodPost, "/raw", bearer, `{}`); rr.Code != http.StatusBadRequest || resp.OK {
		t.Fatalf("missing action should 400: %d %s", rr.Code, rr.Body.String())
	}

	// health: seed (4) + jsp fixture (1) sessions, masked summaries only.
	rr, resp := doRaw(t, h, http.MethodPost, "/raw", bearer, healthBody)
	if rr.Code != http.StatusOK || !resp.OK || resp.Action != "health" || resp.Error != "" {
		t.Fatalf("health failed: code=%d body=%s", rr.Code, rr.Body.String())
	}
	for _, secret := range []string{"Logos_2026_9f2c", "cache_key", "redispass", "topsecret"} {
		if strings.Contains(rr.Body.String(), secret) {
			t.Fatalf("health leaked %q: %s", secret, rr.Body.String())
		}
	}
	var hr struct {
		Mode     string `json:"mode"`
		Version  string `json:"version"`
		Sessions []struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			URL   string `json:"url"`
			Lang  string `json:"lang"`
			State string `json:"state"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(resp.Result, &hr); err != nil {
		t.Fatalf("health result decode: %v", err)
	}
	if hr.Mode != "visible" || hr.Version != "0.1.0" || len(hr.Sessions) != 5 {
		t.Fatalf("unexpected health result: %+v", hr)
	}
	foundWeb01 := false
	for _, s := range hr.Sessions {
		if s.ID == "s-web01" {
			foundWeb01 = s.State == "online" && s.Lang == "php"
		}
	}
	if !foundWeb01 {
		t.Fatalf("s-web01 summary missing/wrong: %+v", hr.Sessions)
	}
	if len(events) != 1 || events[0].Kind != "raw" || events[0].Action != "health" || !events[0].OK ||
		events[0].Text != "mode=visible · 自由接管" || events[0].Seq < 1 {
		t.Fatalf("unexpected health event: %+v", events)
	}
	if _, has := events[0].Data["sessions"]; has {
		t.Fatalf("health result leaked into event data: %+v", events[0].Data)
	}
	latest := c.RawLog(1)
	if len(latest) != 1 || latest[0].Actor != "ai" || latest[0].Action != "health" || !latest[0].OK ||
		latest[0].Summary != "mode=visible · 自由接管" {
		t.Fatalf("unexpected health audit: %+v", latest)
	}

	// health with intent: intent stored, text fields masked.
	rr, resp = doRaw(t, h, http.MethodPost, "/raw/", bearer,
		`{"action":"health","params":{},"intent":{"hypothesis":"try password=abc token=xyz","expected":"root","criteria":"ok","evidence":"L1"}}`)
	if rr.Code != http.StatusOK || !resp.OK {
		t.Fatalf("health with intent failed: %d %s", rr.Code, rr.Body.String())
	}
	latest = c.RawLog(1)
	if latest[0].Intent == nil || latest[0].Intent.Evidence != "L1" || latest[0].Intent.Expected != "root" {
		t.Fatalf("intent not stored: %+v", latest[0].Intent)
	}
	if strings.Contains(latest[0].Intent.Hypothesis, "abc") || strings.Contains(latest[0].Intent.Hypothesis, "xyz") {
		t.Fatalf("intent not masked: %q", latest[0].Intent.Hypothesis)
	}

	// session.list
	_, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"session.list","params":{}}`)
	if !resp.OK {
		t.Fatalf("session.list failed: %+v", resp)
	}
	var list []map[string]any
	if err := json.Unmarshal(resp.Result, &list); err != nil || len(list) != 5 {
		t.Fatalf("session.list result len=%d err=%v", len(list), err)
	}
	for _, item := range list {
		if _, has := item["password"]; has {
			t.Fatalf("session.list leaked password key: %v", item)
		}
	}
	// Bad params surface as a business failure, not a panic.
	_, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"exec-visible","params":"oops"}`)
	if resp.OK || resp.Error == "" {
		t.Fatalf("bad params should fail gracefully: %+v", resp)
	}

	// screen: last N lines of the ring buffer.
	c.appendScreen("s-web01", "l1\nl2\nl3\nl4\nl5")
	_, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"screen","params":{"sessionId":"s-web01","lines":2}}`)
	if !resp.OK {
		t.Fatalf("screen failed: %+v", resp)
	}
	var sr struct {
		SessionID string `json:"sessionId"`
		Output    string `json:"output"`
	}
	if err := json.Unmarshal(resp.Result, &sr); err != nil || sr.SessionID != "s-web01" || sr.Output != "l4\nl5" {
		t.Fatalf("unexpected screen result: %+v err=%v", sr, err)
	}
	_, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"screen","params":{"sessionId":"s-web01"}}`)
	if !resp.OK {
		t.Fatalf("screen default failed: %+v", resp)
	}
	if got := c.RawLog(1)[0]; got.Action != "screen" || !strings.Contains(got.Summary, "80 行") {
		t.Fatalf("unexpected screen audit: %+v", got)
	}

	// exec-visible on the JSP fixture fails fast without network I/O.
	_, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"exec-visible","params":{"sessionId":"`+jspSess.ID+`","command":"id"}}`)
	if resp.OK || resp.Error == "" || string(resp.Result) != "null" {
		t.Fatalf("exec-visible jsp: %+v", resp)
	}
	if got := c.RawLog(1)[0]; got.Action != "exec-visible" || got.Actor != "ai" || got.OK {
		t.Fatalf("unexpected exec-visible audit: %+v", got)
	}
	_, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"exec-visible","params":{"sessionId":"`+jspSess.ID+`","command":"  "}}`)
	if resp.OK || !strings.Contains(resp.Error, "empty") {
		t.Fatalf("empty command should fail: %+v", resp)
	}
	_, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"exec-visible","params":{"sessionId":"rev-demo","command":"id"}}`)
	if resp.OK || !strings.Contains(resp.Error, "WriteSession") {
		t.Fatalf("reverse exec should fail with WriteSession hint: %+v", resp)
	}

	// file.* actions fail through the payload adapter without leaking content.
	fileCases := []string{
		`{"action":"file.list","params":{"sessionId":"` + jspSess.ID + `","path":"/var/www/html"}}`,
		`{"action":"file.read","params":{"sessionId":"` + jspSess.ID + `","path":"/etc/passwd"}}`,
		`{"action":"file.write","params":{"sessionId":"` + jspSess.ID + `","path":"/tmp/x","content":"SUPER_SECRET_CONTENT","base64":false}}`,
		`{"action":"file.delete","params":{"sessionId":"` + jspSess.ID + `","path":"/tmp/x"}}`,
		`{"action":"file.mkdir","params":{"sessionId":"` + jspSess.ID + `","path":"/tmp/d"}}`,
	}
	for _, body := range fileCases {
		_, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, body)
		if resp.OK || resp.Error == "" {
			t.Fatalf("file action should fail for jsp session: body=%s resp=%+v", body, resp)
		}
	}

	// tunnel.list (seed has three tunnels, none started yet).
	_, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"tunnel.list"}`)
	if !resp.OK {
		t.Fatalf("tunnel.list failed: %+v", resp)
	}
	var ts []model.Tunnel
	if err := json.Unmarshal(resp.Result, &ts); err != nil || len(ts) != 3 {
		t.Fatalf("tunnel.list result len=%d err=%v", len(ts), err)
	}

	// Tunnel actions using ephemeral/invalid loopback ports only.
	liveTun, err := c.CreateTunnel(model.TunnelRequest{Kind: "socks5", ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("CreateTunnel live: %v", err)
	}
	badTun, err := c.CreateTunnel(model.TunnelRequest{Kind: "listen", ListenAddr: "127.0.0.1:99999"})
	if err != nil {
		t.Fatalf("CreateTunnel bad: %v", err)
	}
	_, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"tunnel.start","params":{"id":"`+liveTun.ID+`"}}`)
	if !resp.OK {
		t.Fatalf("tunnel.start live failed: %+v", resp)
	}
	if stored, err := c.getTunnel(liveTun.ID); err != nil || stored.State != "running" {
		t.Fatalf("live tunnel after raw start = %+v err=%v", stored, err)
	}
	_, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"tunnel.stop","params":{"id":"`+liveTun.ID+`"}}`)
	if !resp.OK {
		t.Fatalf("tunnel.stop live failed: %+v", resp)
	}
	if stored, _ := c.getTunnel(liveTun.ID); stored.State != "stopped" {
		t.Fatalf("live tunnel not stopped after raw stop: %+v", stored)
	}
	_, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"tunnel.start","params":{"id":"`+badTun.ID+`"}}`)
	if resp.OK || resp.Error == "" {
		t.Fatalf("tunnel.start invalid addr should fail: %+v", resp)
	}
	if stored, _ := c.getTunnel(badTun.ID); stored.State != "error" {
		t.Fatalf("bad tunnel state = %q, want error", stored.State)
	}
	_, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"tunnel.start","params":{"id":"missing"}}`)
	if resp.OK || !strings.Contains(resp.Error, "tunnel not found") {
		t.Fatalf("tunnel.start missing: %+v", resp)
	}

	// service.call / plugin actions.
	_, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"service.call","params":{"id":"`+localSvc.ID+`","op":"ping","params":{}}}`)
	if resp.OK || resp.Error == "" {
		t.Fatalf("service.call closed port should fail: %+v", resp)
	}
	if got := c.RawLog(1)[0]; got.Action != "service.call" || got.Actor != "ai" || got.OK {
		t.Fatalf("unexpected service.call audit: %+v", got)
	}
	_, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"plugin.list"}`)
	if !resp.OK {
		t.Fatalf("plugin.list: %+v", resp)
	}
	var pluginsOut []model.PluginInfo
	if err := json.Unmarshal(resp.Result, &pluginsOut); err != nil || len(pluginsOut) == 0 {
		t.Fatalf("plugin.list result len=%d err=%v", len(pluginsOut), err)
	}
	_, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"plugin.invoke","params":{"id":"no-such-plugin","action":"scan","params":{}}}`)
	if resp.OK || resp.Error == "" {
		t.Fatalf("plugin.invoke missing plugin: %+v", resp)
	}
	if got := c.RawLog(1)[0]; got.Action != "plugin.invoke" || got.Actor != "ai" || got.OK {
		t.Fatalf("plugin.invoke audit missing: %+v", got)
	}

	// Unknown action.
	rr, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"nope","params":{}}`)
	if rr.Code != http.StatusOK || resp.OK || resp.Action != "nope" || resp.Error != "unknown action" || string(resp.Result) != "null" {
		t.Fatalf("unknown action response: code=%d body=%s", rr.Code, rr.Body.String())
	}
	if got := c.RawLog(1)[0]; got.Action != "nope" || got.OK || got.Summary != "unknown action" {
		t.Fatalf("unknown action audit: %+v", got)
	}

	// Audit never contains secrets or the raw token.
	audit := auditFileText(t, c)
	for _, secret := range []string{"Logos_2026_9f2c", "redispass", "cache_key", "topsecret", "SUPER_SECRET_CONTENT", info.Token} {
		if strings.Contains(audit, secret) {
			t.Fatalf("audit leaked %q: %s", secret, audit)
		}
	}
	// Raw events: kind raw, monotonically increasing seq, no secrets/results.
	var rawEvents []model.Event
	for _, evt := range events {
		if evt.Kind == "raw" {
			rawEvents = append(rawEvents, evt)
		}
	}
	if len(rawEvents) < 8 {
		t.Fatalf("expected several raw events, got %d", len(rawEvents))
	}
	for i, evt := range rawEvents {
		if evt.TS == 0 || evt.Kind != "raw" {
			t.Fatalf("raw event %d invalid: %+v", i, evt)
		}
		if i > 0 && evt.Seq <= rawEvents[i-1].Seq {
			t.Fatalf("raw event seq not increasing: %+v then %+v", rawEvents[i-1], evt)
		}
	}
	if rawEvents[0].Action != "health" || rawEvents[0].Seq < 1 {
		t.Fatalf("first raw event unexpected: %+v", rawEvents[0])
	}
	evJSON, _ := json.Marshal(events)
	for _, secret := range []string{"Logos_2026_9f2c", "redispass", "topsecret", "SUPER_SECRET_CONTENT", info.Token} {
		if strings.Contains(string(evJSON), secret) {
			t.Fatalf("events leaked %q: %s", secret, evJSON)
		}
	}

	// Token rotation and revocation.
	rotated, err := c.SetRawEnabled(true)
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if rotated.Token == info.Token || len(rotated.Token) != 32 {
		t.Fatalf("token did not rotate: %q -> %q", info.Token, rotated.Token)
	}
	if rr, _ := doRaw(t, h, http.MethodPost, "/raw", bearer, healthBody); rr.Code != http.StatusUnauthorized {
		t.Fatalf("old token should be rejected, got %d", rr.Code)
	}
	if rr, resp := doRaw(t, h, http.MethodPost, "/raw", "Bearer "+rotated.Token, healthBody); rr.Code != http.StatusOK || !resp.OK {
		t.Fatalf("new token should work, got %d %s", rr.Code, rr.Body.String())
	}
	off, err := c.SetRawEnabled(false)
	if err != nil {
		t.Fatalf("disable: %v", err)
	}
	if off.Enabled || off.Token != "" {
		t.Fatalf("disable did not revoke: %+v", off)
	}
	if rr, _ := doRaw(t, h, http.MethodPost, "/raw", "Bearer "+rotated.Token, healthBody); rr.Code != http.StatusForbidden {
		t.Fatalf("after disable should 403, got %d", rr.Code)
	}
	if _, err := os.Stat(filepath.Join(c.dataDir, "run", "raw_token.txt")); !os.IsNotExist(err) {
		t.Fatalf("token file should be removed after disable: %v", err)
	}
	if strings.Contains(auditFileText(t, c), rotated.Token) || strings.Contains(auditFileText(t, c), info.Token) {
		t.Fatal("raw token leaked into audit")
	}
}

func TestDesktopRawListenerRestartAndBindFailure(t *testing.T) {
	dir := t.TempDir()
	addr := freeAddr(t)

	c, err := NewCore(Options{DataDir: dir, Mode: "desktop", Version: "0.1.0"})
	if err != nil {
		t.Fatalf("NewCore: %v", err)
	}
	if err := c.SaveSettings(model.Settings{Theme: "light", AIMode: "visible", RawAddr: addr, TerminalFontSize: 13}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	info, err := c.SetRawEnabled(true)
	if err != nil {
		t.Fatalf("SetRawEnabled desktop: %v", err)
	}
	if !info.Enabled || len(info.Token) != 32 || info.Endpoint != "http://"+addr {
		t.Fatalf("unexpected raw info: %+v", info)
	}

	client := &http.Client{Timeout: 3 * time.Second}
	postRaw := func(client *http.Client, base, token, body string) (int, rawResp) {
		req, _ := http.NewRequest(http.MethodPost, base+"/raw", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST %s/raw: %v", base, err)
		}
		defer res.Body.Close()
		var rr rawResp
		_ = json.NewDecoder(res.Body).Decode(&rr)
		return res.StatusCode, rr
	}

	status, resp := postRaw(client, info.Endpoint, info.Token, `{"action":"health"}`)
	if status != http.StatusOK || !resp.OK {
		t.Fatalf("desktop raw health failed: status=%d resp=%+v", status, resp)
	}
	// Wrong token against the real listener.
	req, _ := http.NewRequest(http.MethodPost, info.Endpoint+"/raw", strings.NewReader(`{"action":"health"}`))
	req.Header.Set("Authorization", "Bearer nope")
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("wrong-token request: %v", err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token status = %d, want 401", res.StatusCode)
	}
	// GET is rejected on the real listener too.
	if res, err := client.Get(info.Endpoint + "/raw"); err == nil {
		_ = res.Body.Close()
		if res.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("GET status = %d, want 405", res.StatusCode)
		}
	}

	c.Shutdown()
	c.Shutdown() // idempotent
	conn, derr := net.DialTimeout("tcp", addr, 300*time.Millisecond)
	if derr == nil {
		_ = conn.Close()
		t.Fatal("listener still accepting after Shutdown")
	}

	// Restart: RawEnabled persisted true, token rotates, Start rebinds.
	c2, err := NewCore(Options{DataDir: dir, Mode: "desktop", Version: "0.1.0"})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer c2.Shutdown()
	info2 := c2.GetRawInfo()
	if !info2.Enabled || len(info2.Token) != 32 || info2.Token == info.Token || info2.Endpoint != info.Endpoint {
		t.Fatalf("unexpected raw info after restart: %+v", info2)
	}
	if err := c2.Start(); err != nil {
		t.Fatalf("Start after restart: %v", err)
	}
	status, resp = postRaw(client, info2.Endpoint, info2.Token, `{"action":"health"}`)
	if status != http.StatusOK || !resp.OK {
		t.Fatalf("restarted raw health failed: status=%d resp=%+v", status, resp)
	}
	// The old token from before the restart is no longer valid.
	req, _ = http.NewRequest(http.MethodPost, info2.Endpoint+"/raw", strings.NewReader(`{"action":"health"}`))
	req.Header.Set("Authorization", "Bearer "+info.Token)
	res, err = client.Do(req)
	if err != nil {
		t.Fatalf("old token request: %v", err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old token after restart status = %d, want 401", res.StatusCode)
	}
	tokenFile, err := os.ReadFile(filepath.Join(dir, "run", "raw_token.txt"))
	if err != nil || strings.TrimSpace(string(tokenFile)) != info2.Token {
		t.Fatalf("token file after restart mismatch: err=%v content=%q", err, tokenFile)
	}

	// Occupied port: the desktop listener must fall back to another free
	// loopback port instead of failing, and advertise the actual endpoint.
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("occupy port: %v", err)
	}
	defer occupied.Close()
	occAddr := occupied.Addr().String()

	c3 := newCoreForTest(t, "desktop", false)
	if err := c3.SaveSettings(model.Settings{Theme: "light", AIMode: "visible", RawAddr: occAddr, TerminalFontSize: 13}); err != nil {
		t.Fatalf("SaveSettings c3: %v", err)
	}
	info3, err := c3.SetRawEnabled(true)
	if err != nil {
		t.Fatalf("SetRawEnabled on occupied port should fall back, got error: %v", err)
	}
	if !info3.Enabled || info3.Token == "" {
		t.Fatalf("fallback enable should be enabled with token: %+v", info3)
	}
	if info3.Endpoint == "http://"+occAddr {
		t.Fatalf("endpoint should move off the occupied address, still %s", info3.Endpoint)
	}
	req3, err := http.NewRequest(http.MethodPost, info3.Endpoint+"/raw", strings.NewReader(`{"action":"health"}`))
	if err != nil {
		t.Fatalf("build fallback raw request: %v", err)
	}
	req3.Header.Set("Content-Type", "application/json")
	req3.Header.Set("Authorization", "Bearer "+info3.Token)
	res3, err := http.DefaultClient.Do(req3)
	if err != nil {
		t.Fatalf("fallback endpoint not reachable at %s: %v", info3.Endpoint, err)
	}
	_ = res3.Body.Close()
	if res3.StatusCode != http.StatusOK {
		t.Fatalf("fallback endpoint status = %d, want 200", res3.StatusCode)
	}
	if _, err := c3.SetRawEnabled(false); err != nil {
		t.Fatalf("disable after fallback: %v", err)
	}

	// Invalid configuration (non-loopback host name) must still fail cleanly
	// and roll back state rather than silently moving ports.
	c4 := newCoreForTest(t, "desktop", false)
	if err := c4.SaveSettings(model.Settings{Theme: "light", AIMode: "visible", RawAddr: "not-loopback.invalid:9222", TerminalFontSize: 13}); err != nil {
		t.Fatalf("SaveSettings c4: %v", err)
	}
	if _, err := c4.SetRawEnabled(true); err == nil {
		t.Fatal("SetRawEnabled with non-loopback host should return error")
	}
	info4 := c4.GetRawInfo()
	if info4.Enabled || info4.Token != "" {
		t.Fatalf("failed enable should roll back state: %+v", info4)
	}
	s := c4.GetSettings()
	s.RawEnabled = true
	if err := c4.store.Put(store.ColSettings, "default", s); err != nil {
		t.Fatalf("store.Put settings: %v", err)
	}
	if err := c4.Start(); err == nil {
		t.Fatal("Start with non-loopback host should return error")
	}
	if info := c4.GetRawInfo(); info.Enabled {
		t.Fatalf("failed Start should not claim enabled: %+v", info)
	}
}

func TestRawExecVisibleEmitsTerminalUpdatesStateAndSilentSuppresses(t *testing.T) {
	c := newCoreForTest(t, "headless", false)
	var events []model.Event
	c.SetEmitter(func(evt model.Event) { events = append(events, evt) })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostFormValue("cmd") == "" {
			return
		}
		payload, _ := json.Marshal(map[string]any{"ok": true, "out": "uid=33(www-data)\n", "err": "", "code": 0})
		fmt.Fprintf(w, "LOGOS_JSON_BEGIN%sLOGOS_JSON_END", base64.StdEncoding.EncodeToString(payload))
	}))
	defer srv.Close()

	sess, err := c.SaveSession(model.Session{Name: "visible-web", URL: srv.URL + "/shell.php", Lang: "php", Payload: "mini_raw", Param: "cmd", State: "offline"})
	if err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	info, err := c.SetRawEnabled(true)
	if err != nil {
		t.Fatalf("SetRawEnabled: %v", err)
	}
	events = nil

	h := c.RawHandler()
	body := `{"action":"exec-visible","params":{"sessionId":"` + sess.ID + `","command":"id"}}`
	_, resp := doRaw(t, h, http.MethodPost, "/raw", "Bearer "+info.Token, body)
	if !resp.OK {
		t.Fatalf("exec-visible failed: %+v", resp)
	}

	// State is persisted as online after a successful RAW exec.
	if got := findSession(t, c, sess.ID); got.State != "online" {
		t.Fatalf("session state = %q, want online", got.State)
	}
	// Screen buffer has the executed block and is available for RAW screen.
	if got := c.readScreen(sess.ID, 80); !strings.Contains(got, "$ id") || !strings.Contains(got, "uid=33(www-data)") {
		t.Fatalf("screen buffer missing exec output: %q", got)
	}
	// Visible mode: raw event + session state event + terminal exec event with
	// structured output for the UI terminal block.
	var terminal *model.Event
	var rawEvt *model.Event
	var sessionEvt *model.Event
	for i := range events {
		evt := &events[i]
		switch {
		case evt.Kind == "terminal" && evt.Action == "exec":
			terminal = evt
		case evt.Kind == "raw" && evt.Action == "exec-visible":
			rawEvt = evt
		case evt.Kind == "session" && evt.Action == "state":
			sessionEvt = evt
		}
	}
	if rawEvt == nil || !rawEvt.OK {
		t.Fatalf("raw exec-visible event missing: %+v", events)
	}
	if sessionEvt == nil || sessionEvt.Data["sessionId"] != sess.ID || sessionEvt.Data["state"] != "online" {
		t.Fatalf("session state event missing: %+v", events)
	}
	if terminal == nil || !terminal.OK || terminal.Data["sessionId"] != sess.ID ||
		terminal.Data["command"] != "id" || terminal.Data["ai"] != true ||
		terminal.Data["stdout"] != "uid=33(www-data)\n" || terminal.Data["exitCode"] != 0 {
		t.Fatalf("visible terminal exec event unexpected: %+v events=%+v", terminal, events)
	}

	// Silent mode: RAW event/audit still recorded, but no terminal UI event.
	if err := c.SaveSettings(model.Settings{Theme: "light", AIMode: "silent", TerminalFontSize: 13}); err != nil {
		t.Fatalf("SaveSettings silent: %v", err)
	}
	events = nil
	_, resp = doRaw(t, h, http.MethodPost, "/raw", "Bearer "+info.Token, body)
	if !resp.OK {
		t.Fatalf("silent exec-visible failed: %+v", resp)
	}
	var silentRaw, silentTerminal int
	for _, evt := range events {
		if evt.Kind == "raw" && evt.Action == "exec-visible" {
			silentRaw++
		}
		if evt.Kind == "terminal" && evt.Action == "exec" {
			silentTerminal++
		}
	}
	if silentRaw != 1 || silentTerminal != 0 {
		t.Fatalf("silent mode events raw=%d terminal=%d: %+v", silentRaw, silentTerminal, events)
	}
}

func TestScreenPersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	c1, err := NewCore(Options{DataDir: dir, Mode: "headless", Version: "0.1.0"})
	if err != nil {
		t.Fatalf("NewCore c1: %v", err)
	}
	c1.appendScreen("s-keep", "$ id\nuid=33(www-data)")
	c1.Shutdown()

	c2, err := NewCore(Options{DataDir: dir, Mode: "headless", Version: "0.1.0"})
	if err != nil {
		t.Fatalf("NewCore c2: %v", err)
	}
	defer c2.Shutdown()
	if got := c2.readScreen("s-keep", 80); !strings.Contains(got, "uid=33(www-data)") || !strings.Contains(got, "$ id") {
		t.Fatalf("screen did not persist across restart: %q", got)
	}
}

func TestRawSessionSaveAndStabilizeActions(t *testing.T) {
	c := newCoreForTest(t, "headless", false)
	h := c.RawHandler()
	info, err := c.SetRawEnabled(true)
	if err != nil {
		t.Fatalf("SetRawEnabled: %v", err)
	}
	bearer := "Bearer " + info.Token

	rr, resp := doRaw(t, h, http.MethodPost, "/raw", bearer,
		`{"action":"session.save","params":{"name":"raw-target","url":"http://127.0.0.1:1/shell.php","lang":"php","payload":"cmd_get","param":"cmd","group":"RAW"}}`)
	if rr.Code != http.StatusOK || !resp.OK {
		t.Fatalf("session.save failed: code=%d body=%s", rr.Code, rr.Body.String())
	}
	var saved model.Session
	if err := json.Unmarshal(resp.Result, &saved); err != nil {
		t.Fatalf("decode saved session: %v", err)
	}
	if !strings.HasPrefix(saved.ID, "s-") || saved.Name != "raw-target" || saved.Payload != "cmd_get" || saved.Kind != "webshell" {
		t.Fatalf("unexpected saved session: %+v", saved)
	}
	if got := c.RawLog(1)[0]; got.Action != "session.save" || !got.OK || !strings.Contains(got.Summary, saved.ID) {
		t.Fatalf("session.save raw audit: %+v", got)
	}

	rr, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"session.save","params":{"name":"no-url"}}`)
	if rr.Code != http.StatusOK || resp.OK || !strings.Contains(resp.Error, "url is required") {
		t.Fatalf("session.save without url should fail: code=%d body=%s", rr.Code, rr.Body.String())
	}

	rr, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"stabilize","params":{"sessionId":"`+saved.ID+`","mode":"sideways","port":4444}}`)
	if rr.Code != http.StatusOK || resp.OK || resp.Error == "" {
		t.Fatalf("stabilize with bad mode should fail: code=%d body=%s", rr.Code, rr.Body.String())
	}
	rr, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"stabilize","params":{"sessionId":"s-missing","mode":"reverse","host":"127.0.0.1","port":4444}}`)
	if rr.Code != http.StatusOK || resp.OK {
		t.Fatalf("stabilize with unknown session should fail: code=%d body=%s", rr.Code, rr.Body.String())
	}
}

func TestRawSessionAndTunnelDeleteActions(t *testing.T) {
	c := newCoreForTest(t, "headless", false)
	h := c.RawHandler()
	info, err := c.SetRawEnabled(true)
	if err != nil {
		t.Fatalf("SetRawEnabled: %v", err)
	}
	bearer := "Bearer " + info.Token

	saved, err := c.SaveSession(model.Session{
		Kind: "webshell", Lang: "php", Name: "raw-del", URL: "http://127.0.0.1:1/shell.php",
		Payload: "cmd_get", Param: "cmd",
	})
	if err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	tn, err := c.CreateTunnel(model.TunnelRequest{Name: "raw-listen", Kind: "listen", ListenAddr: "127.0.0.1:0", SessionID: saved.ID})
	if err != nil {
		t.Fatalf("CreateTunnel: %v", err)
	}

	rr, resp := doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"session.delete","params":{"id":"`+saved.ID+`"}}`)
	if rr.Code != http.StatusOK || !resp.OK || !strings.Contains(string(resp.Result), `"deleted":true`) {
		t.Fatalf("session.delete failed: code=%d body=%s", rr.Code, rr.Body.String())
	}
	if len(c.ListSessions()) != 0 {
		t.Fatalf("session still present after RAW delete: %+v", c.ListSessions())
	}

	rr, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"tunnel.delete","params":{"id":"`+tn.ID+`"}}`)
	if rr.Code != http.StatusOK || !resp.OK || !strings.Contains(string(resp.Result), `"deleted":true`) {
		t.Fatalf("tunnel.delete failed: code=%d body=%s", rr.Code, rr.Body.String())
	}
	if len(c.ListTunnels()) != 0 {
		t.Fatalf("tunnel still present after RAW delete: %+v", c.ListTunnels())
	}

	rr, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"session.delete","params":{}}`)
	if rr.Code != http.StatusOK || resp.OK || !strings.Contains(resp.Error, "id is required") {
		t.Fatalf("session.delete without id should fail: code=%d body=%s", rr.Code, rr.Body.String())
	}
	rr, resp = doRaw(t, h, http.MethodPost, "/raw", bearer, `{"action":"tunnel.delete","params":{"id":"tun-missing"}}`)
	if rr.Code != http.StatusOK || resp.OK {
		t.Fatalf("tunnel.delete unknown id should fail: code=%d body=%s", rr.Code, rr.Body.String())
	}
}
