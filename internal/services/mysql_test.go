package services

import (
	"context"
	"database/sql"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"

	"logos/internal/model"
)

func TestMySQLConnectionConfigDSN(t *testing.T) {
	conn := model.ServiceConn{Type: "mysql", Username: "root", Password: "pass123"}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cfg := mysqlConnectionConfig(ctx, conn, "weird/db name", "logos-mysql-1", "10.0.0.5:3306")
	dsn := cfg.FormatDSN()
	for _, want := range []string{"parseTime=true", "timeout=8s", "readTimeout=20s", "allowNativePasswords"} {
		if want == "allowNativePasswords" {
			if !cfg.AllowNativePasswords {
				t.Fatal("AllowNativePasswords should be true")
			}
			continue
		}
		if !strings.Contains(dsn, want) {
			t.Fatalf("DSN %q missing %q", dsn, want)
		}
	}
	parsed, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("ParseDSN(%q): %v", dsn, err)
	}
	if parsed.DBName != "weird/db name" || parsed.Net != "logos-mysql-1" || parsed.ParseTime != true || !parsed.AllowNativePasswords {
		t.Fatalf("parsed config = %+v", parsed)
	}
	if parsed.Timeout != 8*time.Second {
		t.Fatalf("timeout = %v", parsed.Timeout)
	}
}

func TestMySQLValidation(t *testing.T) {
	m := NewManager()
	ctx := context.Background()
	conn := model.ServiceConn{Type: "mysql", Host: "127.0.0.1", Port: 1, Username: "root", Password: "x"}

	if _, err := m.Call(ctx, conn, "query", map[string]any{}); err == nil || !strings.Contains(err.Error(), "sql") {
		t.Fatalf("query without sql = %v", err)
	}
	if _, err := m.Call(ctx, conn, "query", map[string]any{"sql": "   "}); err == nil {
		t.Fatalf("query blank sql should fail")
	}
	if _, err := m.Call(ctx, conn, "tables", map[string]any{}); err == nil || !strings.Contains(err.Error(), "database") {
		t.Fatalf("tables without database = %v", err)
	}
	if _, err := m.Call(ctx, conn, "bogus", nil); err == nil {
		t.Fatalf("unknown op should fail")
	}
	if _, err := m.Call(context.Background(), model.ServiceConn{Type: "mysql"}, "databases", nil); err == nil {
		t.Fatalf("missing host should fail")
	}
}

func TestMySQLConnectionFailure(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	m := NewManager()
	conn := model.ServiceConn{Type: "mysql", Host: "127.0.0.1", Port: port, Username: "root", Password: "root123"}
	if _, err := m.Call(context.Background(), conn, "databases", nil); err == nil {
		t.Fatal("expected error against closed port")
	}
	tr, err := m.Test(context.Background(), conn)
	if err != nil {
		t.Fatalf("Test should not return go error: %v", err)
	}
	if tr.OK || tr.Message == "" {
		t.Fatalf("Test closed port = %+v", tr)
	}
}

func TestMySQLHelpers(t *testing.T) {
	queryCases := map[string]bool{
		"SELECT 1":                true,
		"  select * from t":       true,
		"SHOW DATABASES":          true,
		"DESCRIBE users":          true,
		"DESC users":              true,
		"EXPLAIN SELECT 1":        true,
		"WITH x AS (SELECT 1)":    true,
		"/* c */ SELECT 1":        true,
		"-- comment\nSELECT 1":    true,
		"INSERT INTO t VALUES(1)": false,
		"UPDATE t SET a=1":        false,
		"DELETE FROM t":           false,
		"CREATE TABLE t (a int)":  false,
		"SET @a = 1":              false,
	}
	for sqlText, want := range queryCases {
		if got := isQueryStatement(sqlText); got != want {
			t.Fatalf("isQueryStatement(%q) = %v, want %v", sqlText, got, want)
		}
	}

	if got := mysqlValueToString(nil); got != nil {
		t.Fatalf("nil value = %#v", got)
	}
	if got := mysqlValueToString([]byte("abc")); got != "abc" {
		t.Fatalf("[]byte value = %#v", got)
	}
	if got := mysqlValueToString(int64(42)); got != "42" {
		t.Fatalf("int64 value = %#v", got)
	}
	if got := mysqlValueToString(float64(1.5)); got != "1.5" {
		t.Fatalf("float64 value = %#v", got)
	}
	if got := mysqlValueToString(true); got != "1" {
		t.Fatalf("bool value = %#v", got)
	}
	tm := time.Date(2026, 12, 15, 9, 8, 7, 0, time.UTC)
	if got := mysqlValueToString(tm); got != "2026-12-15 09:08:07" {
		t.Fatalf("time value = %#v", got)
	}
}

func TestWithMySQLUsesCustomDialer(t *testing.T) {
	// A TCP listener standing in for a MySQL server: it accepts, then closes,
	// so the handshake fails but proves the driver used our custom dialer.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	var accepted atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			_ = c.Close()
		}
	}()
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)

	conn := model.ServiceConn{Type: "mysql", Host: host, Port: port, Username: "root", Password: "root123"}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err = withMySQL(ctx, conn, "testdb", func(db *sql.DB) error { return nil })
	if err == nil {
		t.Fatal("expected handshake error from dummy server")
	}
	if accepted.Load() == 0 {
		t.Fatal("custom dialer was not used")
	}
}
