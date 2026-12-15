package api

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"logos/internal/model"
)

func TestDetectSessionGetShell(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			return
		}
		cmd := r.URL.Query().Get("cmd")
		_, _ = io.WriteString(w, strings.TrimPrefix(cmd, "echo "))
	}))
	defer srv.Close()

	var core Core
	res, err := core.DetectSession(model.DetectRequest{URL: srv.URL + "/uploads/shell.php?cmd="})
	if err != nil {
		t.Fatalf("DetectSession: %v", err)
	}
	if !res.OK || res.Adapter != "cmd_get" || res.Method != "GET" || res.Param != "cmd" {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Attempts) != 1 || !res.Attempts[0].OK {
		t.Fatalf("attempts = %+v", res.Attempts)
	}
	if len(res.Capabilities) != 1 || res.Capabilities[0] != "exec" {
		t.Fatalf("caps = %v", res.Capabilities)
	}
}

func TestDetectSessionPostShell(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			return
		}
		_ = r.ParseForm()
		_, _ = io.WriteString(w, strings.TrimPrefix(r.PostFormValue("cmd"), "echo "))
	}))
	defer srv.Close()

	var core Core
	res, err := core.DetectSession(model.DetectRequest{URL: srv.URL + "/shell.php", Param: "cmd"})
	if err != nil {
		t.Fatalf("DetectSession: %v", err)
	}
	if !res.OK || res.Adapter != "cmd_post" || res.Method != "POST" || res.Param != "cmd" {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Attempts) != 2 || res.Attempts[0].OK || !res.Attempts[1].OK {
		t.Fatalf("attempts = %+v", res.Attempts)
	}
}

func TestDetectSessionMiniRaw(t *testing.T) {
	envelope := func() string {
		j, _ := json.Marshal(map[string]any{"ok": true, "out": "8.1.0", "err": "", "code": 0})
		return "LOGOS_JSON_BEGIN" + base64.StdEncoding.EncodeToString(j) + "LOGOS_JSON_END"
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			return
		}
		_ = r.ParseForm()
		if r.PostFormValue("lgs") == "" {
			return
		}
		_, _ = io.WriteString(w, envelope())
	}))
	defer srv.Close()

	var core Core
	res, err := core.DetectSession(model.DetectRequest{URL: srv.URL + "/shell.php", Param: "lgs"})
	if err != nil {
		t.Fatalf("DetectSession: %v", err)
	}
	if !res.OK || res.Adapter != "mini_raw" || res.Param != "lgs" {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Capabilities) != 2 || res.Capabilities[1] != "file" {
		t.Fatalf("caps = %v", res.Capabilities)
	}
}

func TestDetectSessionFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	var core Core
	res, err := core.DetectSession(model.DetectRequest{URL: srv.URL + "/missing.php", Param: "cmd"})
	if err != nil {
		t.Fatalf("DetectSession: %v", err)
	}
	if res.OK || res.Adapter != "" {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Attempts) != 5 {
		t.Fatalf("attempts = %d, want 5 (%+v)", len(res.Attempts), res.Attempts)
	}
	for _, a := range res.Attempts {
		if a.OK {
			t.Fatalf("unexpected OK attempt: %+v", a)
		}
	}
}

func TestDetectSessionManualAndValidation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_ = r.ParseForm()
			_, _ = io.WriteString(w, strings.TrimPrefix(r.PostFormValue("cmd"), "echo "))
		}
	}))
	defer srv.Close()

	var core Core
	res, err := core.DetectSession(model.DetectRequest{URL: srv.URL, Param: "cmd", Adapter: "cmd_post"})
	if err != nil {
		t.Fatalf("manual DetectSession: %v", err)
	}
	if !res.OK || res.Adapter != "cmd_post" || len(res.Attempts) != 1 {
		t.Fatalf("result = %+v", res)
	}
	if _, err := core.DetectSession(model.DetectRequest{URL: "ftp://x/shell.php"}); err == nil {
		t.Fatal("expected invalid URL error")
	}
	if _, err := core.DetectSession(model.DetectRequest{URL: srv.URL, Param: "bad-param"}); err == nil {
		t.Fatal("expected invalid param error")
	}
	if _, err := core.DetectSession(model.DetectRequest{URL: srv.URL, Adapter: "logos"}); err == nil {
		t.Fatal("expected logos-without-password error")
	}
}
