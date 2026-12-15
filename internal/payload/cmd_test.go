package payload

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"logos/internal/model"
)

func TestCmdGetShell(t *testing.T) {
	var gotMethod, gotParam string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotParam = r.URL.Query().Get("cmd")
		if strings.HasPrefix(gotParam, "echo ") {
			_, _ = io.WriteString(w, strings.TrimPrefix(gotParam, "echo ")+"\n")
			return
		}
		_, _ = io.WriteString(w, "ran: "+gotParam)
	}))
	defer srv.Close()

	sess := model.Session{Lang: "php", Kind: "webshell", Payload: "cmd_get", URL: srv.URL + "/shell.php?cmd="}
	c, err := NewClient(sess, Options{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if c.sess.Param != "cmd" {
		t.Fatalf("default param = %q, want cmd", c.sess.Param)
	}
	tr, err := c.Test(context.Background())
	if err != nil || !tr.OK || len(tr.Capabilities) != 1 || tr.Capabilities[0] != "exec" {
		t.Fatalf("Test = %+v, err=%v", tr, err)
	}
	if gotMethod != http.MethodGet {
		t.Fatalf("method = %q, want GET", gotMethod)
	}
	res, err := c.Exec(context.Background(), "id -u")
	if err != nil {
		t.Fatalf("Exec: %v", err)
	}
	if res.Stdout != "ran: id -u" || res.ExitCode != -1 {
		t.Fatalf("Exec result = %+v", res)
	}
	if gotMethod != http.MethodGet || gotParam != "id -u" {
		t.Fatalf("request = %s %q", gotMethod, gotParam)
	}
	if _, err := c.List(context.Background(), "/"); err == nil || !strings.Contains(err.Error(), "仅支持命令执行") {
		t.Fatalf("List err = %v, want exec-only error", err)
	}
}

func TestCmdPostShell(t *testing.T) {
	var gotMethod, gotParam string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		_ = r.ParseForm()
		gotParam = r.PostFormValue("x")
		_, _ = io.WriteString(w, strings.TrimPrefix(gotParam, "echo "))
	}))
	defer srv.Close()

	sess := model.Session{Lang: "php", Kind: "webshell", Payload: "cmd_post", URL: srv.URL, Param: "x"}
	c, err := NewClient(sess, Options{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	tr, err := c.Test(context.Background())
	if err != nil || !tr.OK {
		t.Fatalf("Test = %+v, err=%v", tr, err)
	}
	if gotMethod != http.MethodPost {
		t.Fatalf("method = %q, want POST", gotMethod)
	}
	if _, err := c.Exec(context.Background(), "whoami"); err != nil {
		t.Fatalf("Exec: %v", err)
	}
	if gotParam != "whoami" {
		t.Fatalf("param = %q, want whoami", gotParam)
	}
}

func TestCmdTestDetectsNonEcho(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "<html>not a shell</html>")
	}))
	defer srv.Close()

	sess := model.Session{Lang: "php", Kind: "webshell", Payload: "cmd_get", URL: srv.URL, Param: "cmd"}
	c, err := NewClient(sess, Options{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	tr, err := c.Test(context.Background())
	if err != nil {
		t.Fatalf("Test err: %v", err)
	}
	if tr.OK || !strings.Contains(tr.Message, "nonce") {
		t.Fatalf("Test = %+v, want nonce mismatch", tr)
	}
}
