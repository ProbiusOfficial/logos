package api

import (
	"strings"
	"testing"

	"logos/internal/model"
)

func TestNormalizeDialHost(t *testing.T) {
	cases := map[string]string{
		"10.8.0.6":                            "10.8.0.6",
		"10.8.0.6:32807":                      "10.8.0.6",
		"http://10.8.0.6:32807/uploads/x.php": "10.8.0.6",
		"":                                    "",
		"localhost":                           "localhost",
		"[::1]:4444":                          "::1",
	}
	for in, want := range cases {
		if got := normalizeDialHost(in); got != want {
			t.Errorf("normalizeDialHost(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDeriveHTTPStableURL(t *testing.T) {
	got, err := deriveHTTPStableURL("http://10.8.0.6:32807/uploads/t2.php?cmd=", "tunnel_ab.php", "")
	if err != nil || got != "http://10.8.0.6:32807/uploads/tunnel_ab.php" {
		t.Fatalf("derive = %q, %v", got, err)
	}
	got, err = deriveHTTPStableURL("http://10.8.0.6/shell.php", "tunnel_ab.php", "")
	if err != nil || got != "http://10.8.0.6/tunnel_ab.php" {
		t.Fatalf("root derive = %q, %v", got, err)
	}
	got, err = deriveHTTPStableURL("anything", "tunnel_ab.php", "https://example.test/x/tunnel_ab.php")
	if err != nil || got != "https://example.test/x/tunnel_ab.php" {
		t.Fatalf("override = %q, %v", got, err)
	}
	if _, err := deriveHTTPStableURL("javascript:alert(1)", "tunnel_ab.php", ""); err == nil {
		t.Fatal("non-http session URL should fail derivation")
	}
	if _, err := deriveHTTPStableURL("http://x/a.php", "t.php", "ftp://x/t.php"); err == nil {
		t.Fatal("non-http override should be rejected")
	}
}

func TestHTTPChannelStaleConnection(t *testing.T) {
	c := newCoreForTest(t, "headless", false)
	sess, err := c.SaveSession(model.Session{
		Kind: "bind", Lang: "shell", Name: "http-shell", URL: "http://127.0.0.1:1/tunnel.php",
		Payload: "bind", State: "online", Capabilities: []string{"exec", "pty"},
		Extra: map[string]string{"connId": "hdead", "transport": "http", "shellType": "bind", "stableMode": "http"},
	})
	if err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	if err := c.WriteSession(sess.ID, "id\r"); err == nil || !strings.Contains(err.Error(), "已断开") {
		t.Fatalf("WriteSession on missing HTTP conn should report disconnected, got %v", err)
	}
	if got := findSession(t, c, sess.ID); got.State != "offline" {
		t.Fatalf("HTTP session should be marked offline, got %q", got.State)
	}
	if err := c.ResizeSession(sess.ID, 100, 30); err == nil || !strings.Contains(err.Error(), "已断开") {
		t.Fatalf("ResizeSession on offline HTTP session should fail, got %v", err)
	}
}
