package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestPersistenceAcrossReopen(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := st.Put(ColSessions, "s-1", map[string]any{"id": "s-1", "name": "one"}); err != nil {
		t.Fatalf("Put s-1: %v", err)
	}
	if err := st.Put(ColSettings, "default", map[string]any{"theme": "dark"}); err != nil {
		t.Fatalf("Put settings: %v", err)
	}
	if err := st.Put(ColSessions, "s-2", map[string]any{"id": "s-2", "name": "two"}); err != nil {
		t.Fatalf("Put s-2: %v", err)
	}
	if err := st.Put(ColSessions, "s-1", map[string]any{"id": "s-1", "name": "one-updated"}); err != nil {
		t.Fatalf("Put update: %v", err)
	}
	if err := st.Delete(ColSessions, "s-2"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := st.Put(ColTunnels, "tun-1", map[string]any{"id": "tun-1", "kind": "socks5"}); err != nil {
		t.Fatalf("Put tunnel: %v", err)
	}
	if err := st.Put(ColMeta, "core", map[string]any{"version": "0.1.0"}); err != nil {
		t.Fatalf("Put meta: %v", err)
	}
	path := st.Path()
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// db.ant must exist, be JSON Lines and compacted on close (one line per doc).
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read db.ant: %v", err)
	}
	lines := nonEmptyLines(string(raw))
	if len(lines) != 4 {
		t.Fatalf("expected 4 compacted records, got %d:\n%s", len(lines), raw)
	}
	for i, line := range lines {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("line %d not JSON: %v (%q)", i, err, line)
		}
	}
	if strings.Contains(string(raw), `"s-2"`) {
		t.Fatalf("deleted document leaked into compacted snapshot: %s", raw)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err == nil && info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("db.ant permissions too open: %v", info.Mode().Perm())
		}
	}

	st2, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st2.Close()

	got, ok := st2.Get(ColSessions, "s-1")
	if !ok {
		t.Fatal("s-1 missing after reopen")
	}
	var doc map[string]any
	if err := json.Unmarshal(got, &doc); err != nil {
		t.Fatalf("decode s-1: %v", err)
	}
	if doc["name"] != "one-updated" {
		t.Fatalf("s-1 not updated: %v", doc)
	}
	if _, ok := st2.Get(ColSessions, "s-2"); ok {
		t.Fatal("s-2 should stay deleted")
	}
	if st2.Len(ColSessions) != 1 {
		t.Fatalf("sessions len = %d, want 1", st2.Len(ColSessions))
	}
	if st2.Len(ColSettings) != 1 || st2.Len(ColTunnels) != 1 || st2.Len(ColMeta) != 1 {
		t.Fatalf("unexpected collection sizes: settings=%d tunnels=%d meta=%d",
			st2.Len(ColSettings), st2.Len(ColTunnels), st2.Len(ColMeta))
	}
	list := st2.List(ColSessions)
	if len(list) != 1 {
		t.Fatalf("List sessions = %d", len(list))
	}
}

func TestAppendLogReplayAndCorruptLines(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := st.Put(ColServices, "svc-a", map[string]any{"id": "svc-a", "port": 6379}); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := st.Put(ColServices, "svc-b", map[string]any{"id": "svc-b", "port": 3306}); err != nil {
		t.Fatalf("Put: %v", err)
	}
	// The log has two append records before any compaction.
	raw, err := os.ReadFile(st.Path())
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if n := len(nonEmptyLines(string(raw))); n != 2 {
		t.Fatalf("expected append log with 2 lines, got %d", n)
	}
	// A second reader replays the append log and sees the documents in order.
	st2, err := Open(dir)
	if err != nil {
		t.Fatalf("Open second: %v", err)
	}
	list := st2.List(ColServices)
	if len(list) != 2 || !strings.Contains(string(list[0]), "svc-a") || !strings.Contains(string(list[1]), "svc-b") {
		t.Fatalf("unexpected replay order: %v", list)
	}
	_ = st2.Close()
	_ = st.Close()

	// Inject a corrupt line and a blank line; reopening must skip them.
	path := filepath.Join(dir, FileName)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("open for corrupt append: %v", err)
	}
	if _, err := f.WriteString("not-json-at-all\n\n{\"c\":\"services\",\"op\":\"put\",\"id\":\"svc-c\",\"doc\":{\"id\":\"svc-c\"}}\n"); err != nil {
		t.Fatalf("write corrupt line: %v", err)
	}
	_ = f.Close()

	st3, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen with corrupt lines: %v", err)
	}
	defer st3.Close()
	if st3.Len(ColServices) != 3 {
		t.Fatalf("services len = %d, want 3 (corrupt line skipped)", st3.Len(ColServices))
	}
	if _, ok := st3.Get(ColServices, "svc-c"); !ok {
		t.Fatal("valid record after corrupt line was not replayed")
	}
}

func TestCloseCompactsSnapshot(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	const n = 60
	for i := 0; i < n; i++ {
		if err := st.Put(ColMeta, "counter", map[string]any{"value": i}); err != nil {
			t.Fatalf("Put %d: %v", i, err)
		}
	}
	before, _ := os.ReadFile(st.Path())
	if lines := len(nonEmptyLines(string(before))); lines != n {
		t.Fatalf("expected %d appended lines, got %d", n, lines)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	after, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	lines := nonEmptyLines(string(after))
	if len(lines) != 1 {
		t.Fatalf("compacted snapshot should have 1 line, got %d", len(lines))
	}
	if !strings.Contains(lines[0], `"value":59`) {
		t.Fatalf("snapshot has stale value: %s", lines[0])
	}

	st2, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st2.Close()
	doc, ok := st2.Get(ColMeta, "counter")
	if !ok || !strings.Contains(string(doc), `"value":59`) {
		t.Fatalf("reopened doc = %s ok=%v", doc, ok)
	}
}

func TestConcurrentAccess(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	const workers = 6
	const perWorker = 8
	var wg sync.WaitGroup
	errCh := make(chan error, workers*perWorker*3)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				id := fmt.Sprintf("doc-%d-%d", w, i)
				if err := st.Put(ColSessions, id, map[string]any{"id": id, "n": i}); err != nil {
					errCh <- err
				}
				if _, ok := st.Get(ColSessions, id); !ok {
					errCh <- fmt.Errorf("missing %s after put", id)
				}
				_ = st.List(ColSessions)
				if i%2 == 0 {
					if err := st.Delete(ColSessions, id); err != nil {
						errCh <- err
					}
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent error: %v", err)
	}
	want := workers * (perWorker / 2)
	if got := st.Len(ColSessions); got != want {
		t.Fatalf("len after concurrent ops = %d, want %d", got, want)
	}
	_ = st.Close()

	st2, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st2.Close()
	if got := st2.Len(ColSessions); got != want {
		t.Fatalf("len after reopen = %d, want %d", got, want)
	}
}

func TestValidationAndClosedStore(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := st.Put("", "id", map[string]any{}); err == nil {
		t.Fatal("Put with empty collection should fail")
	}
	if err := st.Put(ColSessions, "", map[string]any{}); err == nil {
		t.Fatal("Put with empty id should fail")
	}
	if err := st.Put(ColSessions, "x", json.RawMessage("{bad")); err == nil {
		t.Fatal("Put with invalid raw JSON should fail")
	}
	if err := st.Delete(ColSessions, "missing"); err != nil {
		t.Fatalf("deleting missing doc should be a no-op: %v", err)
	}
	if list := st.List("unknown-collection"); list == nil || len(list) != 0 {
		t.Fatalf("unknown collection list = %v", list)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := st.Put(ColSessions, "y", map[string]any{}); err == nil {
		t.Fatal("Put after Close should fail")
	}
}

func nonEmptyLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}
