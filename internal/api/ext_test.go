package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"logos/internal/model"
	"logos/internal/store"
)

func TestPatchSessionAndNotePreserveOtherFields(t *testing.T) {
	c := newCoreForTest(t, "headless", false)
	saved, err := c.SaveSession(model.Session{
		Kind: "webshell", Lang: "php", Name: "web-01", URL: "http://10.0.0.1/shell.php",
		Payload: "mini_raw", Param: "lgs", Password: "secret-pw",
	})
	if err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	name := "web-01-renamed"
	group := "新分组"
	note := "入口机\n第二行备注"
	patched, err := c.PatchSession(saved.ID, model.SessionPatch{Name: &name, Group: &group, Note: &note})
	if err != nil {
		t.Fatalf("PatchSession: %v", err)
	}
	if patched.Name != name || patched.Group != group || patched.Note != note {
		t.Fatalf("unexpected patched session: %+v", patched)
	}
	cur := findSession(t, c, saved.ID)
	if cur.Password != "secret-pw" || cur.URL != saved.URL || cur.Payload != "mini_raw" {
		t.Fatalf("PatchSession clobbered connection fields: %+v", cur)
	}
	empty := "   "
	if _, err := c.PatchSession(saved.ID, model.SessionPatch{Name: &empty}); err == nil {
		t.Fatal("PatchSession should reject an empty name")
	}
	// No-op patch must not fail or change note.
	sameNote := note
	if _, err := c.PatchSession(saved.ID, model.SessionPatch{Note: &sameNote}); err != nil {
		t.Fatalf("no-op PatchSession: %v", err)
	}
}

func TestSettingsExtPanelNormalization(t *testing.T) {
	c := newCoreForTest(t, "headless", false)
	s := c.GetSettings()
	s.ExtPanel = model.ExtPanelConfig{
		Order:   []string{"caps", "overview", "bogus", "caps"},
		Enabled: map[string]bool{"overview": false, "snippets": true},
	}
	if err := c.SaveSettings(s); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	got := c.GetSettings().ExtPanel
	wantOrder := []string{"caps", "overview", "stable", "tty", "snippets", "tunnels", "activity"}
	if strings.Join(got.Order, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("order = %v, want %v", got.Order, wantOrder)
	}
	if got.Enabled["overview"] || !got.Enabled["snippets"] || !got.Enabled["caps"] {
		t.Fatalf("unexpected enabled flags: %+v", got.Enabled)
	}
	// Default config keeps snippets off.
	def := model.DefaultExtPanelConfig()
	if def.Enabled["snippets"] {
		t.Fatal("snippets must be off by default")
	}
}

func TestSetCmdBridgeTogglesCapabilities(t *testing.T) {
	c := newCoreForTest(t, "headless", false)
	s, err := c.SaveSession(model.Session{
		Kind: "webshell", Lang: "php", Name: "cmd-1", URL: "http://10.0.0.1/shell.php?cmd=",
		Payload: "cmd_get", Param: "cmd", Capabilities: []string{"exec"},
	})
	if err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	on, err := c.SetCmdBridge(s.ID, true)
	if err != nil {
		t.Fatalf("SetCmdBridge(true): %v", err)
	}
	if on.Extra["cmdBridge"] != "1" || !strings.Contains(strings.Join(on.Capabilities, ","), "file:cmd") {
		t.Fatalf("unexpected bridge-on session: %+v", on)
	}
	off, err := c.SetCmdBridge(s.ID, false)
	if err != nil {
		t.Fatalf("SetCmdBridge(false): %v", err)
	}
	if _, ok := off.Extra["cmdBridge"]; ok || len(off.Capabilities) != 1 || off.Capabilities[0] != "exec" {
		t.Fatalf("unexpected bridge-off session: %+v", off)
	}
	logos, err := c.SaveSession(model.Session{
		Kind: "webshell", Lang: "php", Name: "logos-1", URL: "http://10.0.0.1/logos.php",
		Payload: "logos", Param: "lgs", Password: "secret-pw",
	})
	if err != nil {
		t.Fatalf("SaveSession logos: %v", err)
	}
	if _, err := c.SetCmdBridge(logos.ID, true); err == nil {
		t.Fatal("SetCmdBridge should reject non-command shells")
	}
}

func TestDetectTTYAndApplyFixWithFakeCommandShell(t *testing.T) {
	nonceRe := regexp.MustCompile(`LGS_TTY_[0-9a-f]+`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cmd := r.URL.Query().Get("cmd")
		switch {
		case strings.Contains(cmd, "uname -s"):
			_, _ = io.WriteString(w, "Linux\n")
		case strings.Contains(cmd, "TTY="):
			_, _ = io.WriteString(w, "TTY=not a tty\nTERM=\nSIZE=Inappropriate ioctl for device\nTOOLS=python3 script base64 \n")
		case strings.Contains(cmd, "command -v script"):
			_, _ = io.WriteString(w, "OK\n")
		case strings.Contains(cmd, "script -qc"):
			if m := nonceRe.FindString(cmd); m != "" {
				_, _ = io.WriteString(w, m+"\n")
			}
		default:
			_, _ = io.WriteString(w, "ok\n")
		}
	}))
	defer srv.Close()

	c := newCoreForTest(t, "headless", false)
	s, err := c.SaveSession(model.Session{
		Kind: "webshell", Lang: "php", Name: "cmd-tty", URL: srv.URL + "/shell.php",
		Payload: "cmd_get", Param: "cmd", Capabilities: []string{"exec"},
	})
	if err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	det, err := c.DetectTTY(s.ID)
	if err != nil {
		t.Fatalf("DetectTTY: %v", err)
	}
	if !det.OK || det.Platform != "Linux" || det.State != "pseudo" || !det.CanFix || det.Recommended != "script" {
		t.Fatalf("unexpected TTY detect result: %+v", det)
	}
	fix, err := c.ApplyTTYFix(s.ID, "script")
	if err != nil {
		t.Fatalf("ApplyTTYFix: %v", err)
	}
	if !fix.OK || fix.State != "fixed" || fix.Technique != "script" {
		t.Fatalf("unexpected TTY fix result: %+v", fix)
	}
	cur := findSession(t, c, s.ID)
	if cur.Extra["ttyWrapper"] != "script" || cur.Extra["ttyState"] != "fixed" {
		t.Fatalf("TTY fix not persisted: %+v", cur.Extra)
	}
}

func TestUpgradeHelpersAndValidation(t *testing.T) {
	got, err := deriveUpgradeURL("http://10.10.4.22/shell.php?cmd=", "logos_a1b2c3.php")
	if err != nil || got != "http://10.10.4.22/logos_a1b2c3.php" {
		t.Fatalf("deriveUpgradeURL = %q, %v", got, err)
	}
	got, err = deriveUpgradeURL("https://target/app/sub/shell.php?x=1#f", "sh_x.php")
	if err != nil || got != "https://target/app/sub/sh_x.php" {
		t.Fatalf("deriveUpgradeURL subdir = %q, %v", got, err)
	}
	if _, err := deriveUpgradeURL("ftp://bad/x.php", "a.php"); err == nil {
		t.Fatal("deriveUpgradeURL should reject non-http URLs")
	}
	if p := joinTargetDir("/var/www/html", "logos_x.php", "linux"); p != "/var/www/html/logos_x.php" {
		t.Fatalf("joinTargetDir linux = %q", p)
	}
	if p := joinTargetDir(`C:\web`, "logos_x.php", "windows"); p != `C:\web\logos_x.php` {
		t.Fatalf("joinTargetDir windows = %q", p)
	}
	if !upgradeFileRe.MatchString("logos_a1b2c3.php") || upgradeFileRe.MatchString("../x.php") || upgradeFileRe.MatchString("a/b.php") {
		t.Fatal("upgradeFileRe validation mismatch")
	}

	c := newCoreForTest(t, "headless", false)
	s, err := c.SaveSession(model.Session{
		Kind: "webshell", Lang: "php", Name: "logos-1", URL: "http://10.0.0.1/logos.php",
		Payload: "logos", Param: "lgs", Password: "secret-pw",
	})
	if err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	res, err := c.UpgradeSession(model.UpgradeSessionRequest{SessionID: s.ID, Target: "logos"})
	if err == nil || res.OK {
		t.Fatalf("UpgradeSession should reject non-command shells: res=%+v err=%v", res, err)
	}
}

func TestScreenAndResizeSessionValidation(t *testing.T) {
	c := newCoreForTest(t, "headless", false)
	ws, err := c.SaveSession(model.Session{
		Kind: "webshell", Lang: "php", Name: "ws", URL: "http://127.0.0.1:1/shell.php",
		Payload: "cmd_get", Param: "cmd", Capabilities: []string{"exec"},
	})
	if err != nil {
		t.Fatalf("SaveSession webshell: %v", err)
	}
	if got := c.Screen(ws.ID, 10); got != "" {
		t.Fatalf("empty screen expected, got %q", got)
	}
	if err := c.ResizeSession(ws.ID, 80, 24); err == nil {
		t.Fatal("ResizeSession should reject webshell")
	}

	// Legacy stable session (no agentProto) is a silent no-op.
	old, err := c.SaveSession(model.Session{
		Kind: "reverse", Lang: "shell", Name: "old-rev", URL: "127.0.0.1:4444",
		Payload: "reverse", State: "online", Capabilities: []string{"exec", "pty"},
		Extra: map[string]string{"connId": "c1"},
	})
	if err != nil {
		t.Fatalf("SaveSession reverse: %v", err)
	}
	if err := c.ResizeSession(old.ID, 10, 2); err == nil {
		t.Fatal("ResizeSession should reject out-of-range size")
	}
	if err := c.ResizeSession(old.ID, 80, 24); err != nil {
		t.Fatalf("legacy agent resize should be a no-op, got %v", err)
	}

	// New agent: sends the in-band control frame over its live connection.
	raw, _ := c.store.Get(store.ColSessions, old.ID)
	var cur model.Session
	_ = json.Unmarshal(raw, &cur)
	if cur.Extra == nil {
		cur.Extra = map[string]string{}
	}
	cur.Extra["agentProto"] = "2"
	cur.Extra["connId"] = "missing-conn"
	if _, err := c.SaveSession(cur); err != nil {
		t.Fatalf("annotate reverse: %v", err)
	}
	if err := c.ResizeSession(old.ID, 60, 20); err == nil || !strings.Contains(err.Error(), "已断开") {
		t.Fatalf("new agent resize with missing conn should report a disconnected shell, got %v", err)
	}
	if got := findSession(t, c, old.ID); got.State != "offline" {
		t.Fatalf("stale connection should mark session offline after resize, got %q", got.State)
	}
}

func TestStaleStableSessionMarkedOffline(t *testing.T) {
	dir := t.TempDir()
	c1 := newCoreInDir(t, dir, "headless", false)
	rev, err := c1.SaveSession(model.Session{
		Kind: "reverse", Lang: "shell", Name: "stale-rev", URL: "10.0.0.9:35552",
		Payload: "reverse", State: "online", Capabilities: []string{"exec", "pty"},
		Extra: map[string]string{"connId": "c1", "shellType": "reverse"},
	})
	if err != nil {
		t.Fatalf("SaveSession reverse: %v", err)
	}
	// Sending input while no live connection exists must fail with a clear
	// message and flip the persisted session to offline.
	c2 := newCoreInDir(t, dir, "headless", false)
	if err := c2.WriteSession(rev.ID, "id\r"); err == nil || !strings.Contains(err.Error(), "已断开") {
		t.Fatalf("WriteSession on stale conn should report disconnected, got %v", err)
	}
	if got := findSession(t, c2, rev.ID); got.State != "offline" {
		t.Fatalf("session should be offline after stale write, got %q", got.State)
	}

	// A restart must reconcile persisted reverse/bind sessions that were left
	// online by a previous process (their runtime connections are gone).
	online, err := c2.SaveSession(model.Session{
		Kind: "bind", Lang: "shell", Name: "stale-bind", URL: "10.0.0.9:4444",
		Payload: "bind", State: "online", Capabilities: []string{"exec", "pty"},
		Extra: map[string]string{"connId": "d1", "shellType": "bind"},
	})
	if err != nil {
		t.Fatalf("SaveSession bind: %v", err)
	}
	c2.Shutdown()
	c3 := newCoreInDir(t, dir, "headless", false)
	for _, id := range []string{rev.ID, online.ID} {
		if got := findSession(t, c3, id); got.State != "offline" {
			t.Fatalf("boot should mark %s offline, got %q", id, got.State)
		}
	}
}

func TestStableSessionInheritsOriginGroup(t *testing.T) {
	c := newCoreForTest(t, "headless", false)
	src, err := c.SaveSession(model.Session{
		Name: "wb-group", URL: "http://10.0.0.1/shell.php", Kind: "webshell",
		Lang: "php", Payload: "cmd_get", Param: "cmd", Group: "靶机",
	})
	if err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	c.onTunnelNotify("bind", "connected", "正连", true, map[string]any{
		"connID":          "g1",
		"remote":          "10.0.0.1:4444",
		"originSessionId": src.ID,
	})
	got, err := c.getSession("rev-g1")
	if err != nil {
		t.Fatalf("get bind session: %v", err)
	}
	if got.Group != "靶机" {
		t.Fatalf("bind session group = %q, want inherited %q", got.Group, "靶机")
	}
	// Without an origin session the legacy fallback stays in place.
	c.onTunnelNotify("bind", "connected", "正连", true, map[string]any{
		"connID": "g2", "remote": "10.0.0.2:5555",
	})
	plain, err := c.getSession("rev-g2")
	if err != nil {
		t.Fatalf("get plain bind session: %v", err)
	}
	if plain.Group != "正向 Shell" {
		t.Fatalf("fallback group = %q, want 正向 Shell", plain.Group)
	}
	// Origin without a group also falls back instead of clearing the group.
	src2, err := c.SaveSession(model.Session{
		Name: "wb-nogroup", URL: "http://10.0.0.1/s2.php", Kind: "webshell",
		Lang: "php", Payload: "cmd_get", Param: "cmd",
	})
	if err != nil {
		t.Fatalf("SaveSession2: %v", err)
	}
	c.onTunnelNotify("bind", "connected", "正连", true, map[string]any{
		"connID": "g3", "remote": "10.0.0.3:6666", "originSessionId": src2.ID,
	})
	plain2, err := c.getSession("rev-g3")
	if err != nil {
		t.Fatalf("get plain2 session: %v", err)
	}
	if plain2.Group != "正向 Shell" {
		t.Fatalf("ungrouped origin group = %q, want 正向 Shell", plain2.Group)
	}
}
