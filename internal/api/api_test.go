package api

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"logos/internal/model"
)

func newCoreForTest(t *testing.T, mode string, seed bool) *Core {
	t.Helper()
	return newCoreInDir(t, t.TempDir(), mode, seed)
}

func newCoreInDir(t *testing.T, dir, mode string, seed bool) *Core {
	t.Helper()
	c, err := NewCore(Options{DataDir: dir, Mode: mode, Version: "0.1.0", SeedDemo: seed})
	if err != nil {
		t.Fatalf("NewCore: %v", err)
	}
	t.Cleanup(c.Shutdown)
	return c
}

func auditFileText(t *testing.T, c *Core) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(c.dataDir, "run", "audit.jsonl"))
	if err != nil {
		t.Fatalf("read audit file: %v", err)
	}
	return string(b)
}

func findSession(t *testing.T, c *Core, id string) model.Session {
	t.Helper()
	for _, s := range c.ListSessions() {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("session %s not found in %v", id, c.ListSessions())
	return model.Session{}
}

func TestBootstrapDefaultsAndEmptyLists(t *testing.T) {
	c := newCoreForTest(t, "desktop", false)
	b := c.Bootstrap()
	if b.Version != "0.1.0" || b.Mode != "desktop" || b.DataDir != c.dataDir {
		t.Fatalf("unexpected bootstrap: %+v", b)
	}
	if !reflect.DeepEqual(b.Settings, model.DefaultSettings()) {
		t.Fatalf("default settings mismatch: %+v", b.Settings)
	}
	if b.Raw.Enabled || b.Raw.Token != "" || b.Raw.Endpoint != "http://127.0.0.1:9222" || b.Raw.Mode != "visible" {
		t.Fatalf("unexpected initial raw info: %+v", b.Raw)
	}
	if s := c.ListSessions(); s == nil || len(s) != 0 {
		t.Fatalf("empty ListSessions = %#v", s)
	}
	if ts := c.ListTunnels(); ts == nil || len(ts) != 0 {
		t.Fatalf("empty ListTunnels = %#v", ts)
	}
	if sv := c.ListServices(); sv == nil || len(sv) != 0 {
		t.Fatalf("empty ListServices = %#v", sv)
	}
	// Sample plugins are installed on startup.
	ps := c.ListPlugins()
	if len(ps) == 0 {
		t.Fatalf("expected bundled sample plugins, got %#v", ps)
	}
	hasFlag, hasReport := false, false
	for _, p := range ps {
		if p.ID == "flag-collector" {
			hasFlag = true
		}
		if p.ID == "report-export" {
			hasReport = true
		}
	}
	if !hasFlag || !hasReport {
		t.Fatalf("expected flag-collector and report-export samples, got %+v", ps)
	}
	if tl := c.ListTimeline(0, ""); tl == nil || len(tl) != 0 {
		t.Fatalf("empty ListTimeline = %#v", tl)
	}
	// db.ant exists and is readable.
	if _, err := os.Stat(filepath.Join(c.dataDir, "db.ant")); err != nil {
		t.Fatalf("db.ant missing: %v", err)
	}
}

func TestSeedDemoDataAndIdempotence(t *testing.T) {
	dir := t.TempDir()
	c1, err := NewCore(Options{DataDir: dir, Mode: "headless", Version: "0.1.0", SeedDemo: true})
	if err != nil {
		t.Fatalf("NewCore seeded: %v", err)
	}

	sessions := c1.ListSessions()
	if len(sessions) != 4 {
		t.Fatalf("seed sessions = %d, want 4", len(sessions))
	}
	byID := map[string]model.Session{}
	for _, s := range sessions {
		byID[s.ID] = s
	}
	web01, ok := byID["s-web01"]
	if !ok {
		t.Fatal("s-web01 missing")
	}
	if web01.URL != "http://10.10.20.14/shell.php" || web01.Lang != "php" || web01.Payload != "logos" ||
		web01.Param != "lgs" || web01.Password != "Logos_2026_9f2c" || web01.State != "online" ||
		web01.Group != "内网靶场 04" || len(web01.Capabilities) != 4 {
		t.Fatalf("unexpected s-web01: %+v", web01)
	}
	web02 := byID["s-web02"]
	if web02.URL != "http://10.10.20.22/shell.jsp" || web02.Lang != "jsp" || web02.Payload != "jsp_raw" || web02.State != "online" {
		t.Fatalf("unexpected s-web02: %+v", web02)
	}
	cache03 := byID["s-cache03"]
	if cache03.Payload != "mini_base64" || cache03.Encode != "base64" || cache03.Password != "cache_key" || cache03.State != "degraded" {
		t.Fatalf("unexpected s-cache03: %+v", cache03)
	}
	rev := byID["rev-demo"]
	if rev.Kind != "reverse" || rev.Lang != "shell" || rev.Payload != "reverse" || rev.State != "online" ||
		rev.Extra["tunnelId"] != "tun-listen1" || rev.Extra["connId"] != "demo" || rev.Extra["remote"] != "10.10.30.8:51234" {
		t.Fatalf("unexpected rev-demo: %+v", rev)
	}

	tunnels := c1.ListTunnels()
	if len(tunnels) != 3 {
		t.Fatalf("seed tunnels = %d, want 3", len(tunnels))
	}
	for _, tn := range tunnels {
		if tn.State != "stopped" {
			t.Fatalf("seed tunnel %s state = %s, want stopped", tn.ID, tn.State)
		}
	}
	if t1 := tunnels[0]; t1.ID != "tun-socks1" || t1.Kind != "socks5" || t1.ListenAddr != "127.0.0.1:1080" || t1.SessionID != "s-web01" {
		t.Fatalf("unexpected tun-socks1: %+v", t1)
	}
	if t2 := tunnels[1]; t2.ID != "tun-fwd1" || t2.Kind != "forward" || t2.ListenAddr != "127.0.0.1:13306" || t2.TargetAddr != "10.10.30.5:3306" || t2.SessionID != "rev-demo" {
		t.Fatalf("unexpected tun-fwd1: %+v", t2)
	}
	if t3 := tunnels[2]; t3.ID != "tun-listen1" || t3.Kind != "listen" || t3.ListenAddr != "0.0.0.0:4455" {
		t.Fatalf("unexpected tun-listen1: %+v", t3)
	}

	services := c1.ListServices()
	if len(services) != 8 {
		t.Fatalf("seed services = %d, want 8", len(services))
	}
	svcByID := map[string]model.ServiceConn{}
	for _, s := range services {
		if s.State != "unknown" {
			t.Fatalf("seed service %s state = %s", s.ID, s.State)
		}
		svcByID[s.ID] = s
	}
	if s := svcByID["svc-redis"]; s.Type != "redis" || s.Host != "10.10.30.5" || s.Port != 6379 || s.Password != "redispass" {
		t.Fatalf("unexpected svc-redis: %+v", s)
	}
	if s := svcByID["svc-mysql"]; s.Type != "mysql" || s.Port != 3306 || s.Username != "root" || s.Password != "root123" {
		t.Fatalf("unexpected svc-mysql: %+v", s)
	}
	if s := svcByID["svc-ftp"]; s.Type != "ftp" || s.Port != 21 || s.Username != "ftp" || s.Password != "ftp" {
		t.Fatalf("unexpected svc-ftp: %+v", s)
	}
	if s := svcByID["svc-smb"]; s.Type != "smb" || s.Port != 445 || s.Username != "guest" {
		t.Fatalf("unexpected svc-smb: %+v", s)
	}
	if s := svcByID["svc-ssh"]; s.Type != "ssh" || s.Port != 22 || s.Username != "dev" || s.Password != "dev" {
		t.Fatalf("unexpected svc-ssh: %+v", s)
	}
	if svcByID["svc-memcached"].Port != 11211 || svcByID["svc-mongodb"].Port != 27017 || svcByID["svc-elasticsearch"].Port != 9200 {
		t.Fatalf("unexpected ports: %+v", svcByID)
	}

	sysAudit := c1.ListTimeline(200, "system")
	if len(sysAudit) != 1 || sysAudit[0].Action != "seed" || !sysAudit[0].OK || !strings.Contains(sysAudit[0].Summary, "演示数据已载入") {
		t.Fatalf("unexpected seed audit: %+v", sysAudit)
	}
	if raw := auditFileText(t, c1); strings.Contains(raw, "Logos_2026_9f2c") || strings.Contains(raw, "redispass") || strings.Contains(raw, "root123") {
		t.Fatalf("seed passwords leaked into audit: %s", raw)
	}

	// Add a user session, shut down and reopen with SeedDemo: data stays, no reseed.
	if _, err := c1.SaveSession(model.Session{Name: "mine", URL: "http://127.0.0.1:9/x.php"}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	c1.Shutdown()

	c2, err := NewCore(Options{DataDir: dir, Mode: "headless", Version: "0.1.0", SeedDemo: true})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer c2.Shutdown()
	if got := len(c2.ListSessions()); got != 5 {
		t.Fatalf("sessions after reopen = %d, want 5", got)
	}
	if got := len(c2.ListTunnels()); got != 3 {
		t.Fatalf("tunnels after reopen = %d, want 3", got)
	}
	if got := len(c2.ListServices()); got != 8 {
		t.Fatalf("services after reopen = %d, want 8", got)
	}
	if got := len(c2.ListTimeline(200, "system")); got != 1 {
		t.Fatalf("system audit rows after reopen = %d, want 1", got)
	}
	// No seed when empty and SeedDemo false.
	c3 := newCoreForTest(t, "headless", false)
	if got := len(c3.ListSessions()); got != 0 {
		t.Fatalf("unseeded sessions = %d", got)
	}
}

func TestSaveSessionDefaultsUpdateAndPersistence(t *testing.T) {
	dir := t.TempDir()
	c, err := NewCore(Options{DataDir: dir, Mode: "desktop", Version: "0.1.0"})
	if err != nil {
		t.Fatalf("NewCore: %v", err)
	}
	var events []model.Event
	c.SetEmitter(func(evt model.Event) { events = append(events, evt) })

	const secret = "pw_secret_123"
	created, err := c.SaveSession(model.Session{Name: "web-a", URL: "http://10.0.0.1/shell.php", Password: secret})
	if err != nil {
		t.Fatalf("SaveSession create: %v", err)
	}
	if !strings.HasPrefix(created.ID, "s-") || len(created.ID) != 8 {
		t.Fatalf("unexpected id: %q", created.ID)
	}
	if created.Kind != "webshell" || created.Lang != "php" || created.Payload != "mini_raw" ||
		created.Param != "lgs" || created.Encode != "raw" || created.State != "offline" {
		t.Fatalf("defaults not applied: %+v", created)
	}
	if created.CreatedAt == 0 || created.UpdatedAt == 0 || created.Password != secret {
		t.Fatalf("timestamps/password wrong: %+v", created)
	}
	if created.Capabilities == nil {
		t.Fatal("capabilities should be an empty slice, not nil")
	}
	if len(events) != 1 || events[0].Kind != "session" || events[0].Action != "save" || events[0].Seq != 1 {
		t.Fatalf("unexpected save events: %+v", events)
	}
	if strings.Contains(events[0].Text, secret) {
		t.Fatalf("password leaked in event: %+v", events[0])
	}
	rawAudit := auditFileText(t, c)
	if strings.Contains(rawAudit, secret) {
		t.Fatalf("password leaked in audit file: %s", rawAudit)
	}
	if !strings.Contains(rawAudit, `"action":"session.save"`) || !strings.Contains(rawAudit, `"actor":"human"`) {
		t.Fatalf("session.save audit missing: %s", rawAudit)
	}

	// Encode derivation.
	for payloadName, wantEncode := range map[string]string{
		"mini_base64": "base64",
		"mini_obf":    "obf",
		"logos":       "raw",
		"mini_raw":    "raw",
	} {
		s, err := c.SaveSession(model.Session{Name: payloadName, URL: "http://10.0.0.1/x.php", Payload: payloadName})
		if err != nil {
			t.Fatalf("SaveSession %s: %v", payloadName, err)
		}
		if s.Encode != wantEncode {
			t.Fatalf("payload %s encode = %s, want %s", payloadName, s.Encode, wantEncode)
		}
	}

	// Validation.
	if _, err := c.SaveSession(model.Session{Name: "no-url", URL: ""}); err == nil {
		t.Fatal("webshell without URL should fail")
	}
	if _, err := c.SaveSession(model.Session{Name: "bad-kind", URL: "http://x", Kind: "bogus"}); err == nil {
		t.Fatal("invalid kind should fail")
	}
	rev, err := c.SaveSession(model.Session{Name: "rev", Kind: "reverse"})
	if err != nil {
		t.Fatalf("reverse without URL should be allowed: %v", err)
	}
	if rev.Kind != "reverse" || rev.ID == "" {
		t.Fatalf("unexpected reverse session: %+v", rev)
	}

	// Update preserves CreatedAt.
	time.Sleep(5 * time.Millisecond)
	updated, err := c.SaveSession(model.Session{
		ID:       created.ID,
		Name:     "web-a-renamed",
		URL:      "http://10.0.0.1/changed.php",
		Payload:  "mini_obf",
		State:    "online",
		Password: "new-pw",
	})
	if err != nil {
		t.Fatalf("SaveSession update: %v", err)
	}
	if updated.CreatedAt != created.CreatedAt {
		t.Fatalf("CreatedAt not preserved: %d vs %d", updated.CreatedAt, created.CreatedAt)
	}
	if updated.UpdatedAt < created.UpdatedAt {
		t.Fatalf("UpdatedAt went backwards: %d < %d", updated.UpdatedAt, created.UpdatedAt)
	}
	if updated.Name != "web-a-renamed" || updated.Encode != "obf" || updated.State != "online" {
		t.Fatalf("update not applied: %+v", updated)
	}

	// Emitter panics must not break the engine.
	c.SetEmitter(func(evt model.Event) { panic("emitter boom") })
	if _, err := c.SaveSession(model.Session{Name: "panic-test", URL: "http://10.0.0.2/x.php"}); err != nil {
		t.Fatalf("SaveSession with panicking emitter: %v", err)
	}
	c.SetEmitter(nil)

	c.Shutdown()

	// Reopen and verify persistence.
	c2, err := NewCore(Options{DataDir: dir, Mode: "desktop", Version: "0.1.0"})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer c2.Shutdown()
	got := findSession(t, c2, created.ID)
	if got.Name != "web-a-renamed" || got.Password != "new-pw" || got.Encode != "obf" || got.State != "online" {
		t.Fatalf("persisted session mismatch: %+v", got)
	}
	if got.CreatedAt != created.CreatedAt {
		t.Fatalf("persisted CreatedAt mismatch: %d vs %d", got.CreatedAt, created.CreatedAt)
	}
	if audit := auditFileText(t, c2); strings.Contains(audit, "new-pw") || strings.Contains(audit, secret) {
		t.Fatalf("passwords leaked after reopen: %s", audit)
	}

	// Delete.
	if err := c2.DeleteSession("does-not-exist"); err == nil {
		t.Fatal("DeleteSession missing should error")
	}
	if err := c2.DeleteSession(created.ID); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	for _, s := range c2.ListSessions() {
		if s.ID == created.ID {
			t.Fatal("deleted session still listed")
		}
	}
	if err := c2.DeleteSession(created.ID); err == nil {
		t.Fatal("second DeleteSession should error")
	}
	if !strings.Contains(auditFileText(t, c2), `"action":"session.delete"`) {
		t.Fatal("session.delete audit missing")
	}
}

func TestDeleteSessionStopsRelatedTunnels(t *testing.T) {
	c := newCoreForTest(t, "desktop", false)
	sess, err := c.SaveSession(model.Session{Name: "web", URL: "http://10.0.0.1/shell.php"})
	if err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	tun, err := c.CreateTunnel(model.TunnelRequest{Name: "fwd", Kind: "forward", SessionID: sess.ID, TargetAddr: "10.0.0.2:3306"})
	if err != nil {
		t.Fatalf("CreateTunnel: %v", err)
	}
	if err := c.DeleteSession(sess.ID); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	found := false
	for _, tn := range c.ListTunnels() {
		if tn.ID == tun.ID {
			found = true
			if tn.State != "stopped" || tn.SessionID != sess.ID {
				t.Fatalf("related tunnel not stopped/kept: %+v", tn)
			}
		}
	}
	if !found {
		t.Fatal("related tunnel record should be kept")
	}
}

func TestTestSessionExecAndWriteSession(t *testing.T) {
	c := newCoreForTest(t, "headless", true)
	var events []model.Event
	c.SetEmitter(func(evt model.Event) { events = append(events, evt) })

	if _, err := c.TestSession("missing"); err == nil {
		t.Fatal("TestSession missing should error")
	}
	res, err := c.TestSession("rev-demo")
	if err != nil || !res.OK || !strings.Contains(res.Message, "reverse shell 在线") {
		t.Fatalf("reverse test: res=%+v err=%v", res, err)
	}
	offRev, err := c.SaveSession(model.Session{Name: "off-rev", URL: "10.0.0.9:4444", Kind: "reverse", State: "offline"})
	if err != nil {
		t.Fatalf("SaveSession reverse: %v", err)
	}
	res, err = c.TestSession(offRev.ID)
	if err != nil || res.OK || res.Message != "连接已断开" {
		t.Fatalf("offline reverse test: res=%+v err=%v", res, err)
	}

	// JSP webshell sessions are rejected by the payload adapter before any
	// network I/O, so probe failures are captured in TestResult with nil error.
	jspSess, err := c.SaveSession(model.Session{Name: "web-jsp", URL: "http://127.0.0.1:1/shell.jsp", Lang: "jsp", Payload: "jsp_raw"})
	if err != nil {
		t.Fatalf("SaveSession jsp: %v", err)
	}
	res, err = c.TestSession(jspSess.ID)
	if err != nil {
		t.Fatalf("TestSession returned error: %v", err)
	}
	if res.OK || res.Message == "" {
		t.Fatalf("expected captured probe failure, got %+v", res)
	}
	if got := findSession(t, c, jspSess.ID); got.State != "offline" {
		t.Fatalf("state after failed test = %q, want offline", got.State)
	}
	if !strings.Contains(auditFileText(t, c), `"action":"session.test"`) {
		t.Fatal("session.test audit missing")
	}

	// Exec error paths.
	if _, err := c.Exec(jspSess.ID, "   "); err == nil {
		t.Fatal("empty command should error")
	}
	if _, err := c.Exec("missing", "id"); err == nil {
		t.Fatal("Exec missing session should error")
	}
	if _, err := c.Exec("rev-demo", "id"); err == nil || !strings.Contains(err.Error(), "WriteSession") {
		t.Fatalf("Exec reverse error = %v", err)
	}
	if _, err := c.Exec(jspSess.ID, "id"); err == nil {
		t.Fatalf("Exec jsp session should error, got nil")
	}
	timeline := c.ListTimeline(50, "human")
	foundExec := false
	for _, ev := range timeline {
		if ev.Action == "exec" && ev.Session == jspSess.ID && !ev.OK {
			foundExec = true
		}
	}
	if !foundExec {
		t.Fatalf("failed exec audit not found: %+v", timeline)
	}
	foundTerminal := false
	for _, ev := range events {
		if ev.Kind == "terminal" && ev.Action == "exec" && ev.Data["sessionId"] == jspSess.ID {
			foundTerminal = true
		}
	}
	if !foundTerminal {
		t.Fatalf("terminal exec event not emitted: %+v", events)
	}

	// WriteSession error paths.
	if err := c.WriteSession(jspSess.ID, "id\n"); err == nil {
		t.Fatal("WriteSession on webshell should error")
	}
	if err := c.WriteSession("missing", "id\n"); err == nil {
		t.Fatal("WriteSession missing should error")
	}
	if err := c.WriteSession("rev-demo", "id\n"); err == nil {
		t.Fatal("WriteSession with no live reverse connection should error")
	}

	// File operations against a JSP session fail at the payload adapter and
	// do not write file.* audit rows on failure.
	before := len(c.ListTimeline(1000, "human"))
	if _, err := c.ListFiles(jspSess.ID, "/"); err == nil {
		t.Fatal("ListFiles should fail for JSP session")
	}
	if _, err := c.ReadFile(jspSess.ID, "/etc/passwd"); err == nil {
		t.Fatal("ReadFile should fail for JSP session")
	}
	if err := c.WriteFile(jspSess.ID, "/tmp/a", "hello", false); err == nil {
		t.Fatal("WriteFile should fail for JSP session")
	}
	if err := c.DeleteFile(jspSess.ID, "/tmp/a"); err == nil {
		t.Fatal("DeleteFile should fail for JSP session")
	}
	if err := c.Mkdir(jspSess.ID, "/tmp/d"); err == nil {
		t.Fatal("Mkdir should fail for JSP session")
	}
	if err := c.RenameFile(jspSess.ID, "/a", "/b"); err == nil {
		t.Fatal("RenameFile should fail for JSP session")
	}
	if _, err := c.ListFiles("missing", "/"); err == nil {
		t.Fatal("ListFiles missing session should error")
	}
	if after := len(c.ListTimeline(1000, "human")); after != before {
		t.Fatalf("file failure wrote audit rows: %d -> %d", before, after)
	}

	// Generator: valid request produces code; only metadata is audited and the
	// source/password never reach the audit trail.
	gen, err := c.GenerateShell(model.GenRequest{Lang: "php", Kind: "mini", Encode: "raw", Param: "lgs", Password: "topsecret-generator-pw"})
	if err != nil {
		t.Fatalf("GenerateShell valid: %v", err)
	}
	if gen.Code == "" || gen.Filename == "" || gen.Lang != "php" {
		t.Fatalf("unexpected generated result: %+v", gen)
	}
	audit := auditFileText(t, c)
	if strings.Contains(audit, "topsecret-generator-pw") || strings.Contains(audit, "<?php") {
		t.Fatal("generator source/password leaked into audit")
	}
	if !strings.Contains(audit, `"action":"shell.generate"`) || !strings.Contains(audit, "filename=") {
		t.Fatal("shell.generate audit missing metadata")
	}
	if _, err := c.GenerateShell(model.GenRequest{Lang: "jsp", Kind: "mini"}); err == nil {
		t.Fatal("GenerateShell jsp should error")
	}
}

func TestSettingsValidationAndPersistence(t *testing.T) {
	dir := t.TempDir()
	c, err := NewCore(Options{DataDir: dir, Mode: "headless", Version: "0.1.0"})
	if err != nil {
		t.Fatalf("NewCore: %v", err)
	}
	if err := c.SaveSettings(model.Settings{Theme: "blue", AIMode: "visible"}); err == nil {
		t.Fatal("invalid theme should fail")
	}
	if err := c.SaveSettings(model.Settings{Theme: "dark", AIMode: "loud"}); err == nil {
		t.Fatal("invalid aiMode should fail")
	}
	if err := c.SaveSettings(model.Settings{
		Theme:            "dark",
		AIMode:           "silent",
		Offline:          true,
		RawAddr:          "",
		RawEnabled:       true, // must be ignored
		TerminalFontSize: 99,
	}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	s := c.GetSettings()
	if s.Theme != "dark" || s.AIMode != "silent" || !s.Offline || s.RawAddr != "127.0.0.1:9222" ||
		s.TerminalFontSize != 18 || s.RawEnabled {
		t.Fatalf("unexpected saved settings: %+v", s)
	}
	if err := c.SaveSettings(model.Settings{Theme: "light", AIMode: "visible", RawAddr: " 127.0.0.1:9333 ", TerminalFontSize: 1, RawEnabled: true}); err != nil {
		t.Fatalf("SaveSettings clamp: %v", err)
	}
	s = c.GetSettings()
	if s.TerminalFontSize != 12 || s.RawAddr != "127.0.0.1:9333" || s.RawEnabled {
		t.Fatalf("clamp/default failed: %+v", s)
	}

	// Raw token enable/rotate/revoke in headless mode (no listener).
	if info := c.GetRawInfo(); info.Enabled || info.Token != "" || info.Endpoint != "http://127.0.0.1:9333" || info.Mode != "visible" {
		t.Fatalf("unexpected raw info before enable: %+v", info)
	}
	info, err := c.SetRawEnabled(true)
	if err != nil {
		t.Fatalf("SetRawEnabled(true): %v", err)
	}
	if !info.Enabled || len(info.Token) != 32 || info.Mode != "visible" || info.Endpoint != "http://127.0.0.1:9333" {
		t.Fatalf("unexpected enabled info: %+v", info)
	}
	if _, err := hex.DecodeString(info.Token); err != nil {
		t.Fatalf("token is not hex: %q", info.Token)
	}
	tokenPath := filepath.Join(dir, "run", "raw_token.txt")
	rawToken, err := os.ReadFile(tokenPath)
	if err != nil || strings.TrimSpace(string(rawToken)) != info.Token {
		t.Fatalf("token file mismatch: err=%v content=%q token=%q", err, rawToken, info.Token)
	}
	if s := c.GetSettings(); !s.RawEnabled {
		t.Fatal("RawEnabled was not persisted when enabling")
	}
	// Enabling again rotates the token.
	info2, err := c.SetRawEnabled(true)
	if err != nil {
		t.Fatalf("SetRawEnabled(true) again: %v", err)
	}
	if info2.Token == info.Token || len(info2.Token) != 32 {
		t.Fatalf("token did not rotate: %q -> %q", info.Token, info2.Token)
	}
	// Disabling clears the token and token file.
	info3, err := c.SetRawEnabled(false)
	if err != nil {
		t.Fatalf("SetRawEnabled(false): %v", err)
	}
	if info3.Enabled || info3.Token != "" {
		t.Fatalf("token not revoked: %+v", info3)
	}
	if _, err := os.Stat(tokenPath); !os.IsNotExist(err) {
		t.Fatalf("token file should be removed on disable, stat err=%v", err)
	}
	if s := c.GetSettings(); s.RawEnabled {
		t.Fatal("RawEnabled should be false after disable")
	}
	c.Shutdown()

	c2, err := NewCore(Options{DataDir: dir, Mode: "headless", Version: "0.1.0"})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer c2.Shutdown()
	s2 := c2.GetSettings()
	if s2.Theme != "light" || s2.AIMode != "visible" || s2.RawAddr != "127.0.0.1:9333" || s2.TerminalFontSize != 12 || s2.RawEnabled {
		t.Fatalf("settings not persisted: %+v", s2)
	}
}

func TestTunnelCRUDAndPreflight(t *testing.T) {
	c := newCoreForTest(t, "headless", false)
	var events []model.Event
	c.SetEmitter(func(evt model.Event) { events = append(events, evt) })

	if _, err := c.CreateTunnel(model.TunnelRequest{Kind: "bogus"}); err == nil {
		t.Fatal("invalid tunnel kind should fail")
	}
	if _, err := c.CreateTunnel(model.TunnelRequest{Kind: "forward"}); err == nil {
		t.Fatal("forward without target should fail")
	}

	socks, err := c.CreateTunnel(model.TunnelRequest{Kind: "socks5"})
	if err != nil {
		t.Fatalf("CreateTunnel socks5: %v", err)
	}
	if !strings.HasPrefix(socks.ID, "tun-") || len(socks.ID) != 10 || socks.ListenAddr != "127.0.0.1:1080" || socks.State != "stopped" || socks.Name == "" {
		t.Fatalf("unexpected socks5: %+v", socks)
	}
	fwd, err := c.CreateTunnel(model.TunnelRequest{Kind: "forward", TargetAddr: "10.0.0.5:3306", SessionID: "s-1"})
	if err != nil {
		t.Fatalf("CreateTunnel forward: %v", err)
	}
	if fwd.ListenAddr != "127.0.0.1:13306" || fwd.TargetAddr != "10.0.0.5:3306" || fwd.SessionID != "s-1" {
		t.Fatalf("unexpected forward: %+v", fwd)
	}
	lis, err := c.CreateTunnel(model.TunnelRequest{Kind: "listen", Name: "inbound"})
	if err != nil {
		t.Fatalf("CreateTunnel listen: %v", err)
	}
	if lis.ListenAddr != "0.0.0.0:4455" || lis.Name != "inbound" || lis.State != "stopped" {
		t.Fatalf("unexpected listen: %+v", lis)
	}
	if len(c.ListTunnels()) != 3 {
		t.Fatalf("ListTunnels len = %d", len(c.ListTunnels()))
	}
	if !strings.Contains(auditFileText(t, c), `"action":"tunnel.create"`) {
		t.Fatal("tunnel.create audit missing")
	}

	if err := c.StartTunnel("missing"); err == nil {
		t.Fatal("StartTunnel missing should error")
	}
	// Real tunnel manager: start a socks5 tunnel on an ephemeral loopback port.
	liveTun, err := c.CreateTunnel(model.TunnelRequest{Kind: "socks5", ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("CreateTunnel ephemeral: %v", err)
	}
	if err := c.StartTunnel(liveTun.ID); err != nil {
		t.Fatalf("StartTunnel: %v", err)
	}
	stored, err := c.getTunnel(liveTun.ID)
	if err != nil || stored.State != "running" || stored.Error != "" || stored.ListenAddr == "127.0.0.1:0" {
		t.Fatalf("stored tunnel after start = %+v err=%v", stored, err)
	}
	foundRunning := false
	for _, tn := range c.ListTunnels() {
		if tn.ID == liveTun.ID {
			foundRunning = true
			if tn.State != "running" || tn.Connections != 0 {
				t.Fatalf("merged live tunnel wrong: %+v", tn)
			}
		}
	}
	if !foundRunning {
		t.Fatal("live tunnel missing from ListTunnels")
	}
	if !strings.Contains(auditFileText(t, c), `"action":"tunnel.start"`) {
		t.Fatal("tunnel.start audit missing")
	}

	// Failed start: invalid listen port is persisted as state=error.
	badTun, err := c.CreateTunnel(model.TunnelRequest{Kind: "listen", ListenAddr: "127.0.0.1:99999"})
	if err != nil {
		t.Fatalf("CreateTunnel bad: %v", err)
	}
	if err := c.StartTunnel(badTun.ID); err == nil {
		t.Fatal("StartTunnel invalid listen addr should error")
	}
	storedBad, err := c.getTunnel(badTun.ID)
	if err != nil || storedBad.State != "error" || storedBad.Error == "" {
		t.Fatalf("stored tunnel after failed start = %+v err=%v", storedBad, err)
	}
	foundFail := false
	for _, evt := range events {
		if evt.Kind == "tunnel" && evt.Action == "start" && !evt.OK {
			foundFail = true
		}
	}
	if !foundFail {
		t.Fatalf("failed tunnel.start event missing: %+v", events)
	}

	if err := c.StopTunnel(liveTun.ID); err != nil {
		t.Fatalf("StopTunnel: %v", err)
	}
	stored, _ = c.getTunnel(liveTun.ID)
	if stored.State != "stopped" || stored.Error != "" {
		t.Fatalf("tunnel not stopped: %+v", stored)
	}
	if err := c.StopTunnel(socks.ID); err != nil {
		t.Fatalf("StopTunnel never-started: %v", err)
	}
	stored, _ = c.getTunnel(socks.ID)
	if stored.State != "stopped" || stored.Error != "" {
		t.Fatalf("stopped tunnel state wrong: %+v", stored)
	}
	if err := c.StopTunnel("missing"); err == nil {
		t.Fatal("StopTunnel missing should error")
	}
	if err := c.DeleteTunnel("missing"); err == nil {
		t.Fatal("DeleteTunnel missing should error")
	}
	for _, id := range []string{liveTun.ID, badTun.ID, socks.ID} {
		if err := c.DeleteTunnel(id); err != nil {
			t.Fatalf("DeleteTunnel %s: %v", id, err)
		}
	}
	if len(c.ListTunnels()) != 2 {
		t.Fatalf("ListTunnels after delete = %d", len(c.ListTunnels()))
	}

	// Preflight: success, dial failure and invalid kind all return nil error.
	pre, err := c.PreflightTunnel(model.TunnelRequest{Kind: "socks5", ListenAddr: "127.0.0.1:0"})
	if err != nil || !pre.OK {
		t.Fatalf("PreflightTunnel socks5: res=%+v err=%v", pre, err)
	}
	pre, err = c.PreflightTunnel(model.TunnelRequest{Kind: "forward", TargetAddr: "127.0.0.1:1"})
	if err != nil || pre.OK || pre.Message == "" {
		t.Fatalf("PreflightTunnel unreachable target: res=%+v err=%v", pre, err)
	}
	pre, err = c.PreflightTunnel(model.TunnelRequest{Kind: "bogus"})
	if err != nil || pre.OK {
		t.Fatalf("PreflightTunnel bad kind: res=%+v err=%v", pre, err)
	}
}

func TestServicesCRUDAndCalls(t *testing.T) {
	c := newCoreForTest(t, "headless", false)

	ports := map[string]int{
		"redis": 6379, "mysql": 3306, "ftp": 21, "smb": 445, "ssh": 22,
		"memcached": 11211, "mongodb": 27017, "elasticsearch": 9200, "generic": 0,
	}
	for typ, wantPort := range ports {
		s, err := c.SaveService(model.ServiceConn{Name: typ + "-svc", Type: typ, Host: "10.0.0.1"})
		if err != nil {
			t.Fatalf("SaveService %s: %v", typ, err)
		}
		if !strings.HasPrefix(s.ID, "svc-") || len(s.ID) != 10 {
			t.Fatalf("bad service id %q", s.ID)
		}
		if s.Port != wantPort || s.State != "unknown" || s.CreatedAt == 0 || s.UpdatedAt == 0 {
			t.Fatalf("service %s defaults wrong: %+v", typ, s)
		}
	}
	legacy, err := c.SaveService(model.ServiceConn{Name: "legacy", Host: "127.0.0.1", Port: 1, Password: "topsecret123"})
	if err != nil {
		t.Fatalf("SaveService legacy: %v", err)
	}
	if legacy.Type != "redis" || legacy.Port != 1 {
		t.Fatalf("legacy defaults wrong: %+v", legacy)
	}
	time.Sleep(3 * time.Millisecond)
	updated, err := c.SaveService(model.ServiceConn{ID: legacy.ID, Name: "legacy2", Host: "127.0.0.1", Port: 1, Password: "topsecret123"})
	if err != nil {
		t.Fatalf("SaveService update: %v", err)
	}
	if updated.CreatedAt != legacy.CreatedAt {
		t.Fatalf("service CreatedAt not preserved: %d vs %d", updated.CreatedAt, legacy.CreatedAt)
	}
	if len(c.ListServices()) != len(ports)+1 {
		t.Fatalf("ListServices len = %d", len(c.ListServices()))
	}
	rawAudit := auditFileText(t, c)
	if strings.Contains(rawAudit, "topsecret123") || strings.Contains(rawAudit, "password") {
		t.Fatalf("service password leaked in audit: %s", rawAudit)
	}
	if !strings.Contains(rawAudit, `"action":"service.save"`) {
		t.Fatal("service.save audit missing")
	}

	// TestService against a closed loopback port: failure is captured in
	// TestResult with nil error and the state becomes offline.
	res, err := c.TestService(legacy.ID)
	if err != nil {
		t.Fatalf("TestService err = %v", err)
	}
	if res.OK || res.Message == "" {
		t.Fatalf("unexpected TestService result: %+v", res)
	}
	gotService, err := c.getService(legacy.ID)
	if err != nil || gotService.State != "offline" {
		t.Fatalf("service state after failed test = %+v err=%v", gotService, err)
	}
	if _, err := c.TestService("missing"); err == nil {
		t.Fatal("TestService missing should error")
	}

	// CallService surfaces protocol/connection errors and audits
	// service.<type>.<op>.
	if _, err := c.CallService("missing", "ping", nil); err == nil {
		t.Fatal("CallService missing should error")
	}
	if _, err := c.CallService(legacy.ID, "", nil); err == nil {
		t.Fatal("CallService empty op should error")
	}
	if _, err := c.CallService(legacy.ID, "ping", nil); err == nil {
		t.Fatal("CallService against closed port should return error")
	}
	timeline := c.ListTimeline(100, "human")
	foundCall := false
	for _, ev := range timeline {
		if ev.Action == "service.redis.ping" && !ev.OK {
			foundCall = true
		}
	}
	if !foundCall {
		t.Fatalf("service.redis.ping audit missing: %+v", timeline)
	}
	if raw := auditFileText(t, c); strings.Contains(raw, "topsecret123") {
		t.Fatalf("password leaked after CallService: %s", raw)
	}

	if err := c.DeleteService("missing"); err == nil {
		t.Fatal("DeleteService missing should error")
	}
	if err := c.DeleteService(legacy.ID); err != nil {
		t.Fatalf("DeleteService: %v", err)
	}
	if _, err := c.getService(legacy.ID); err == nil {
		t.Fatal("deleted service still present")
	}
	if !strings.Contains(auditFileText(t, c), `"action":"service.delete"`) {
		t.Fatal("service.delete audit missing")
	}
}

func TestReverseNotifyCreatesSessionAndEmitsEvents(t *testing.T) {
	c := newCoreForTest(t, "headless", true)
	var events []model.Event
	c.SetEmitter(func(evt model.Event) { events = append(events, evt) })

	c.onTunnelNotify("reverse", "connected", "", true, map[string]any{
		"tunnelId":   "tun-listen1",
		"connID":     "c9",
		"remote":     "10.0.0.5:4444",
		"listenAddr": "0.0.0.0:4455",
	})
	s := findSession(t, c, "rev-c9")
	if s.Name != "10.0.0.5 反连" || s.Kind != "reverse" || s.Lang != "shell" || s.Payload != "reverse" ||
		s.URL != "10.0.0.5:4444" || s.State != "online" || s.Group != "反向监听 :4455" {
		t.Fatalf("unexpected reverse session: %+v", s)
	}
	if len(s.Capabilities) != 2 || s.Capabilities[0] != "exec" || s.Capabilities[1] != "pty" {
		t.Fatalf("reverse capabilities = %v", s.Capabilities)
	}
	if s.Extra["tunnelId"] != "tun-listen1" || s.Extra["connId"] != "c9" || s.Extra["remote"] != "10.0.0.5:4444" {
		t.Fatalf("reverse extra = %v", s.Extra)
	}
	if len(events) != 1 || events[0].Kind != "reverse" || events[0].Action != "connected" || !events[0].OK {
		t.Fatalf("unexpected connected events: %+v", events)
	}
	timeline := c.ListTimeline(100, "system")
	found := false
	for _, ev := range timeline {
		if ev.Action == "reverse.connected" && ev.Session == "rev-c9" {
			found = true
		}
	}
	if !found {
		t.Fatalf("reverse.connected audit missing: %+v", timeline)
	}

	c.onTunnelNotify("terminal", "output", "", true, map[string]any{"connID": "c9", "output": "hello from shell\n"})
	if len(events) != 2 || events[1].Kind != "terminal" || events[1].Action != "output" ||
		events[1].Data["sessionId"] != "rev-c9" || events[1].Data["output"] != "hello from shell\n" {
		t.Fatalf("unexpected terminal event: %+v", events)
	}
	if got := c.readScreen("rev-c9", 80); !strings.Contains(got, "hello from shell") {
		t.Fatalf("reverse output not in screen buffer: %q", got)
	}

	c.onTunnelNotify("reverse", "disconnected", "", true, map[string]any{"connID": "c9", "tunnelId": "tun-listen1"})
	if got := findSession(t, c, "rev-c9"); got.State != "offline" {
		t.Fatalf("reverse state after disconnect = %q", got.State)
	}
	if len(events) != 3 || events[2].Kind != "reverse" || events[2].Action != "disconnected" {
		t.Fatalf("unexpected disconnect event: %+v", events)
	}
	if !strings.Contains(auditFileText(t, c), `"action":"reverse.disconnected"`) {
		t.Fatal("reverse.disconnected audit missing")
	}
}

func TestPluginAndGeneratorMethods(t *testing.T) {
	c := newCoreForTest(t, "headless", false)
	var events []model.Event
	c.SetEmitter(func(evt model.Event) { events = append(events, evt) })

	ps := c.ListPlugins()
	if len(ps) == 0 {
		t.Fatalf("ListPlugins = %#v", ps)
	}
	hasSample := false
	for _, p := range ps {
		if p.ID == "flag-collector" {
			hasSample = true
		}
	}
	if !hasSample {
		t.Fatalf("flag-collector sample missing: %+v", ps)
	}

	if err := c.SetPluginEnabled("flag-collector", false); err != nil {
		t.Fatalf("SetPluginEnabled false: %v", err)
	}
	if err := c.SetPluginEnabled("flag-collector", true); err != nil {
		t.Fatalf("SetPluginEnabled true: %v", err)
	}
	if err := c.SetPluginEnabled("no-such-plugin", true); err == nil {
		t.Fatal("SetPluginEnabled missing plugin should error")
	}
	audit := auditFileText(t, c)
	if !strings.Contains(audit, `"action":"plugin.toggle"`) {
		t.Fatal("plugin.toggle audit missing")
	}

	if _, err := c.InvokePlugin("no-such-plugin", "scan", map[string]any{"text": "flag{abc}"}); err == nil {
		t.Fatal("InvokePlugin missing plugin should error")
	}
	audit = auditFileText(t, c)
	if !strings.Contains(audit, `"action":"plugin.no-such-plugin.scan"`) || !strings.Contains(audit, `"actor":"plugin"`) {
		t.Fatalf("plugin audit missing: %s", audit)
	}
	foundAuditEvt := false
	for _, evt := range events {
		if evt.Kind == "audit" && evt.Action == "plugin.no-such-plugin.scan" && !evt.OK {
			foundAuditEvt = true
		}
	}
	if !foundAuditEvt {
		t.Fatalf("plugin invoke audit event missing: %+v", events)
	}

	// Generator: valid request succeeds; audit only captures metadata.
	gen, err := c.GenerateShell(model.GenRequest{Lang: "php", Kind: "mini", Param: "lgs", Encode: "raw", Password: "secretpw"})
	if err != nil {
		t.Fatalf("GenerateShell: %v", err)
	}
	if gen.Code == "" || gen.Filename == "" {
		t.Fatalf("unexpected generator result: %+v", gen)
	}
	audit = auditFileText(t, c)
	if strings.Contains(audit, "secretpw") || strings.Contains(audit, "<?php") {
		t.Fatal("generator password/source leaked")
	}
	if !strings.Contains(audit, `"action":"shell.generate"`) || !strings.Contains(audit, "filename=") {
		t.Fatal("shell.generate audit missing metadata")
	}
	if _, err := c.GenerateShell(model.GenRequest{Lang: "jsp"}); err == nil {
		t.Fatal("GenerateShell jsp should error")
	}
}
