package services

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"logos/internal/model"
)

func esConnFromURL(t *testing.T, rawURL string) model.ServiceConn {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatalf("parse port: %v", err)
	}
	return model.ServiceConn{Type: "elasticsearch", Host: u.Hostname(), Port: port}
}

func TestElasticsearchOps(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/_cluster/health", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			// no auth configured in this test; accept anonymous
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"cluster_name":"logos-test","status":"green","number_of_nodes":3}`))
	})
	mux.HandleFunc("/_cat/indices", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("format") != "json" {
			http.Error(w, "format must be json", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"index":"logs-2026"},{"index":"users"}]`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	m := NewManager()
	ctx := context.Background()
	conn := esConnFromURL(t, srv.URL)

	res, err := m.Call(ctx, conn, "health", nil)
	if err != nil {
		t.Fatalf("health: %v", err)
	}
	if res.Data["status"] != "green" || res.Data["cluster_name"] != "logos-test" {
		t.Fatalf("health = %+v", res.Data)
	}

	res, err = m.Call(ctx, conn, "indices", nil)
	if err != nil {
		t.Fatalf("indices: %v", err)
	}
	idx, ok := res.Data["indices"].([]string)
	if !ok || len(idx) != 2 || idx[0] != "logs-2026" || idx[1] != "users" {
		t.Fatalf("indices = %#v", res.Data["indices"])
	}

	tr, err := m.Test(ctx, conn)
	if err != nil {
		t.Fatalf("Test go error: %v", err)
	}
	if !tr.OK || !strings.Contains(tr.Message, "green") {
		t.Fatalf("Test = %+v", tr)
	}

	if _, err := m.Call(ctx, conn, "bogus", nil); err == nil {
		t.Fatal("unknown op should fail")
	}

	// wrong port -> failure
	bad := conn
	bad.Port = 1
	tr, err = m.Test(ctx, bad)
	if err != nil {
		t.Fatalf("Test go error: %v", err)
	}
	if tr.OK || tr.Message == "" {
		t.Fatalf("Test bad port = %+v", tr)
	}
}

func TestElasticsearchErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
	}))
	defer srv.Close()
	m := NewManager()
	conn := esConnFromURL(t, srv.URL)
	if _, err := m.Call(context.Background(), conn, "health", nil); err == nil {
		t.Fatal("expected error for HTTP 401")
	} else if !strings.Contains(err.Error(), "401") {
		t.Fatalf("error should mention status: %v", err)
	}
	tr, err := m.Test(context.Background(), conn)
	if err != nil {
		t.Fatalf("Test go error: %v", err)
	}
	if tr.OK {
		t.Fatalf("Test = %+v", tr)
	}
}
