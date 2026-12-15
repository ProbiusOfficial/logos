package audit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"logos/internal/model"
)

func readAuditLines(t *testing.T, path string) []model.TimelineEvent {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read audit: %v", err)
	}
	var out []model.TimelineEvent
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev model.TimelineEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue // corrupt lines are skipped by design
		}
		out = append(out, ev)
	}
	return out
}

func TestHashChainMaskingAndList(t *testing.T) {
	dir := t.TempDir()
	l, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if got := l.Path(); got != filepath.Join(dir, "run", "audit.jsonl") && !strings.HasSuffix(got, filepath.Join("run", "audit.jsonl")) {
		t.Fatalf("unexpected path: %s", got)
	}

	ev1, err := l.Append(model.TimelineEvent{
		Actor:   "human",
		Action:  "session.save",
		Session: "s-1",
		Summary: "save http://u:p@h/x?pass=abc&x=1 password=secret token: tok123 Bearer abc.def",
		OK:      true,
	})
	if err != nil {
		t.Fatalf("Append 1: %v", err)
	}
	if ev1.ID != "ev-1" || ev1.TS == 0 || ev1.Hash == "" {
		t.Fatalf("ev1 fields: %+v", ev1)
	}
	if ev1.Hash != ComputeHash("", ev1) {
		t.Fatalf("ev1 hash mismatch")
	}
	if strings.Contains(ev1.Summary, "secret") || strings.Contains(ev1.Summary, "tok123") || strings.Contains(ev1.Summary, "abc.def") {
		t.Fatalf("summary not masked: %s", ev1.Summary)
	}
	// The URL's user:pass must be masked too.
	if strings.Contains(ev1.Summary, ":p@") {
		t.Fatalf("URL credentials not masked: %s", ev1.Summary)
	}

	ev2, err := l.Append(model.TimelineEvent{
		Actor:   "AI",
		Action:  "health",
		Summary: "mode=visible · 自由接管",
		OK:      true,
		Intent:  &model.Intent{Hypothesis: "h", Evidence: "L1"},
	})
	if err != nil {
		t.Fatalf("Append 2: %v", err)
	}
	if ev2.ID != "ev-2" {
		t.Fatalf("ev2 id = %s", ev2.ID)
	}
	if ev2.Actor != "ai" {
		t.Fatalf("actor should be lowercased, got %q", ev2.Actor)
	}
	if ev2.Hash != ComputeHash(ev1.Hash, ev2) {
		t.Fatalf("ev2 hash does not chain from ev1")
	}
	if ev2.Intent == nil || ev2.Intent.Evidence != "L1" {
		t.Fatalf("intent not stored: %+v", ev2.Intent)
	}

	// Verify the on-disk JSONL independently.
	path := filepath.Join(dir, "run", "audit.jsonl")
	onDisk := readAuditLines(t, path)
	if len(onDisk) != 2 {
		t.Fatalf("on-disk lines = %d", len(onDisk))
	}
	if onDisk[0].Hash != ComputeHash("", onDisk[0]) {
		t.Fatalf("on-disk ev1 hash chain invalid")
	}
	if onDisk[1].Hash != ComputeHash(onDisk[0].Hash, onDisk[1]) {
		t.Fatalf("on-disk ev2 hash chain invalid")
	}
	rawFile, _ := os.ReadFile(path)
	if strings.Contains(string(rawFile), "secret") || strings.Contains(string(rawFile), "tok123") || strings.Contains(string(rawFile), ":p@") {
		t.Fatalf("secrets leaked to audit file: %s", rawFile)
	}

	// List returns newest first and filters by actor.
	all := l.List(0, "")
	if len(all) != 2 || all[0].ID != "ev-2" || all[1].ID != "ev-1" {
		t.Fatalf("List all unexpected: %+v", all)
	}
	if got := l.List(1, ""); len(got) != 1 || got[0].ID != "ev-2" {
		t.Fatalf("List limit 1: %+v", got)
	}
	if got := l.List(10, "AI"); len(got) != 1 || got[0].ID != "ev-2" {
		t.Fatalf("List actor ai: %+v", got)
	}
	if got := l.List(10, "human"); len(got) != 1 || got[0].ID != "ev-1" {
		t.Fatalf("List actor human: %+v", got)
	}
	if got := l.List(10, "plugin"); len(got) != 0 {
		t.Fatalf("List actor plugin should be empty: %+v", got)
	}
	if err := l.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestReopenContinuesHashChainAndSkipsCorruptLines(t *testing.T) {
	dir := t.TempDir()
	l, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := l.Append(model.TimelineEvent{Actor: "human", Action: "a", Summary: "first", OK: true}); err != nil {
		t.Fatalf("Append 1: %v", err)
	}
	if _, err := l.Append(model.TimelineEvent{Actor: "system", Action: "b", Summary: "second", OK: true}); err != nil {
		t.Fatalf("Append 2: %v", err)
	}
	if err := l.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	path := filepath.Join(dir, "run", "audit.jsonl")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("append corrupt: %v", err)
	}
	_, _ = f.WriteString("corrupt-line\n{\"id\":\"ev-x\"}\n\n")
	_ = f.Close()

	l2, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer l2.Close()
	before := l2.List(0, "")
	if len(before) != 2 || before[0].ID != "ev-2" || before[1].ID != "ev-1" {
		t.Fatalf("reopen list = %+v", before)
	}

	ev3, err := l2.Append(model.TimelineEvent{Actor: "ai", Action: "c", Summary: "third", OK: true})
	if err != nil {
		t.Fatalf("Append after reopen: %v", err)
	}
	if ev3.ID != "ev-3" {
		t.Fatalf("ev3 id = %s, want ev-3", ev3.ID)
	}
	if ev3.Hash != ComputeHash(before[0].Hash, ev3) {
		t.Fatalf("ev3 does not chain from the last valid record")
	}
	after := l2.List(0, "")
	if len(after) != 3 || after[0].ID != "ev-3" {
		t.Fatalf("after reopen list = %+v", after)
	}
	// The valid chain can still be verified by skipping the corrupt lines.
	onDisk := readAuditLines(t, path)
	var valid []model.TimelineEvent
	for _, ev := range onDisk {
		if ev.ID != "" && ev.Hash != "" {
			valid = append(valid, ev)
		}
	}
	if len(valid) != 3 {
		t.Fatalf("valid on-disk events = %d, want 3", len(valid))
	}
	prev := ""
	for _, ev := range valid {
		if ev.Hash != ComputeHash(prev, ev) {
			t.Fatalf("chain broken at %s", ev.ID)
		}
		prev = ev.Hash
	}
}

func TestSanitize(t *testing.T) {
	cases := []struct {
		in   string
		want string
		leak string
	}{
		{"password=secret", "password=***", "secret"},
		{"pass=abc&x=1", "pass=***&x=1", "abc"},
		{"token=xyz", "token=***", "xyz"},
		{"Authorization: Bearer abc.def-123", "Authorization: Bearer ***", "abc.def-123"},
		{"http://user:pass@host/path", "http://user:***@host/path", "pass"},
		{`{"password":"p@ss"}`, `{"password":***}`, "p@ss"},
		{"token: tok_123", "token: ***", "tok_123"},
		{"nothing sensitive here", "nothing sensitive here", ""},
	}
	for _, tc := range cases {
		got := Sanitize(tc.in)
		if got != tc.want {
			t.Errorf("Sanitize(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if tc.leak != "" && strings.Contains(got, tc.leak) {
			t.Errorf("Sanitize(%q) leaked %q: %q", tc.in, tc.leak, got)
		}
	}
}
