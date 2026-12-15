// Package audit implements the append-only, hash-chained audit log stored at
// DataDir/run/audit.jsonl. Every record is a model.TimelineEvent whose Hash is
// sha256(prevHash + "\n" + json(eventWithoutHash)) in lowercase hex.
package audit

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"logos/internal/model"
)

// FileName is the audit file name inside DataDir/run.
const FileName = "audit.jsonl"

// Log is the concurrency-safe audit trail.
type Log struct {
	path string

	mu       sync.Mutex
	file     *os.File
	events   []model.TimelineEvent // chronological, oldest first
	prevHash string
	seq      int64
	closed   bool
}

// Open opens or creates DataDir/run/audit.jsonl, replaying valid records and
// continuing the hash chain from the last valid record. Corrupt lines are
// skipped.
func Open(dataDir string) (*Log, error) {
	if dataDir == "" {
		dataDir = "data"
	}
	runDir := filepath.Join(dataDir, "run")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return nil, fmt.Errorf("audit: create run dir: %w", err)
	}
	path := filepath.Join(runDir, FileName)
	l := &Log{path: path, events: []model.TimelineEvent{}}

	if f, err := os.Open(path); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			var ev model.TimelineEvent
			if err := json.Unmarshal([]byte(line), &ev); err != nil {
				continue
			}
			if ev.ID == "" || ev.Hash == "" {
				continue
			}
			l.events = append(l.events, ev)
			l.prevHash = ev.Hash
			if n := parseSeq(ev.ID); n > l.seq {
				l.seq = n
			}
		}
		_ = f.Close()
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("audit: read %s: %w", path, err)
	}
	if l.seq == 0 {
		l.seq = int64(len(l.events))
	}

	wf, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("audit: open %s: %w", path, err)
	}
	_ = os.Chmod(path, 0o600)
	l.file = wf
	return l, nil
}

// Path returns the absolute audit file path.
func (l *Log) Path() string {
	if abs, err := filepath.Abs(l.path); err == nil {
		return abs
	}
	return l.path
}

func parseSeq(id string) int64 {
	if !strings.HasPrefix(id, "ev-") {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(id, "ev-"), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// ComputeHash returns the chain hash for ev given the previous record's hash.
// The event's own Hash field is ignored/cleared before marshaling.
func ComputeHash(prevHash string, ev model.TimelineEvent) string {
	ev.Hash = ""
	b, err := json.Marshal(ev)
	if err != nil {
		return ""
	}
	h := sha256.New()
	_, _ = h.Write([]byte(prevHash))
	_, _ = h.Write([]byte("\n"))
	_, _ = h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}

// Append masks the text fields, fills ID/TS if missing, computes the hash
// chain value, appends one JSON line and caches the event.
func (l *Log) Append(ev model.TimelineEvent) (model.TimelineEvent, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return ev, errors.New("audit: closed")
	}
	if ev.TS == 0 {
		ev.TS = time.Now().UnixMilli()
	}
	ev.Actor = strings.ToLower(strings.TrimSpace(ev.Actor))
	if ev.Actor == "" {
		ev.Actor = "human"
	}
	ev.Summary = Sanitize(ev.Summary)
	ev.Session = Sanitize(ev.Session)
	if ev.Intent != nil {
		cp := *ev.Intent
		cp.Hypothesis = Sanitize(cp.Hypothesis)
		cp.Expected = Sanitize(cp.Expected)
		cp.Criteria = Sanitize(cp.Criteria)
		cp.Evidence = Sanitize(cp.Evidence)
		ev.Intent = &cp
	}
	ev.Hash = ""

	l.seq++
	if ev.ID == "" {
		ev.ID = fmt.Sprintf("ev-%d", l.seq)
	} else if n := parseSeq(ev.ID); n > l.seq {
		l.seq = n
	}
	ev.Hash = ComputeHash(l.prevHash, ev)

	line, err := json.Marshal(ev)
	if err != nil {
		l.seq--
		return ev, fmt.Errorf("audit: encode event: %w", err)
	}
	line = append(line, '\n')
	if _, err := l.file.Write(line); err != nil {
		l.seq--
		return ev, fmt.Errorf("audit: write event: %w", err)
	}
	_ = l.file.Sync()
	l.prevHash = ev.Hash
	l.events = append(l.events, ev)
	return ev, nil
}

// List returns events newest first. actor == "" returns every actor, otherwise
// it matches the actor case-insensitively. limit <= 0 returns all events.
func (l *Log) List(limit int, actor string) []model.TimelineEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	actor = strings.ToLower(strings.TrimSpace(actor))
	if limit < 0 {
		limit = 0
	}
	out := make([]model.TimelineEvent, 0, len(l.events))
	for i := len(l.events) - 1; i >= 0; i-- {
		ev := l.events[i]
		if actor != "" && ev.Actor != actor {
			continue
		}
		out = append(out, cloneEvent(ev))
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

func cloneEvent(ev model.TimelineEvent) model.TimelineEvent {
	if ev.Intent != nil {
		cp := *ev.Intent
		ev.Intent = &cp
	}
	return ev
}

// Close closes the underlying file.
func (l *Log) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	l.closed = true
	if l.file != nil {
		err := l.file.Close()
		l.file = nil
		return err
	}
	return nil
}

var (
	// password=..., "password":"...", token: ..., etc.
	reSecretAssign = regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_])(["']?(?:password|passwd|pwd|pass|token|secret|api[_-]?key|access[_-]?key|private[_-]?key)["']?\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s&;,"']+)`)
	reBearer       = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]+`)
	reURLCreds     = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://[^:/\s@]+:)[^@\s/]+@`)
)

// Sanitize masks common secret patterns (password=..., token=..., Bearer xxx,
// URL credentials, ...) in free-form text.
func Sanitize(s string) string {
	if s == "" {
		return s
	}
	s = reURLCreds.ReplaceAllString(s, "${1}***@")
	s = reBearer.ReplaceAllString(s, "Bearer ***")
	s = reSecretAssign.ReplaceAllString(s, "${1}${2}***")
	return s
}
