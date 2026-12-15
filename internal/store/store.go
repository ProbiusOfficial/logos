// Package store implements Logos' single-file document store.
//
// The store keeps every collection in one append-only JSON Lines file
// (DataDir/db.ant), inspired by AntSword's NeDB-style persistence: each line
// is one change record (put/delete), the file is replayed on open and is
// compacted into a fresh snapshot on close or when enough records piled up.
// No SQLite, no CGO.
package store

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

const (
	// FileName is the store file created inside the data directory.
	FileName = "db.ant"

	// compactThreshold triggers an automatic snapshot when the log grows too
	// long. Closing the store always compacts.
	compactThreshold = 1000
)

// Collections owned by the application.
const (
	ColSessions = "sessions"
	ColScreens  = "screens"
	ColTunnels  = "tunnels"
	ColServices = "services"
	ColSettings = "settings"
	ColMeta     = "meta"
)

// record is one JSON Lines entry.
type record struct {
	C   string          `json:"c"`
	Op  string          `json:"op"` // put | del
	ID  string          `json:"id"`
	Doc json.RawMessage `json:"doc,omitempty"`
}

type collection struct {
	order []string
	docs  map[string]json.RawMessage
}

func newCollection() *collection {
	return &collection{docs: map[string]json.RawMessage{}}
}

// Store is a concurrency-safe JSON Lines document store.
type Store struct {
	path string

	mu     sync.Mutex
	cols   map[string]*collection
	file   *os.File
	lines  int
	closed bool
}

// Open opens (or creates) the store inside dataDir, replaying db.ant.
func Open(dataDir string) (*Store, error) {
	if dataDir == "" {
		dataDir = "data"
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("store: create data dir: %w", err)
	}
	path := filepath.Join(dataDir, FileName)
	s := &Store{
		path: path,
		cols: map[string]*collection{},
	}

	if data, err := os.ReadFile(path); err == nil {
		s.replay(data)
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("store: read %s: %w", path, err)
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	_ = os.Chmod(path, 0o600)
	s.file = f

	if s.lines > compactThreshold {
		if err := s.compactLocked(); err != nil {
			_ = f.Close()
			return nil, err
		}
	}
	return s, nil
}

// Path returns the absolute path of db.ant.
func (s *Store) Path() string {
	if abs, err := filepath.Abs(s.path); err == nil {
		return abs
	}
	return s.path
}

// replay applies every valid record from data. Corrupt lines are skipped.
func (s *Store) replay(data []byte) {
	start := 0
	for i := 0; i <= len(data); i++ {
		if i < len(data) && data[i] != '\n' {
			continue
		}
		line := trimLine(data[start:i])
		start = i + 1
		if len(line) == 0 {
			continue
		}
		s.lines++
		var rec record
		if err := json.Unmarshal(line, &rec); err != nil {
			continue
		}
		switch rec.Op {
		case "put":
			if rec.C == "" || rec.ID == "" || len(rec.Doc) == 0 || !json.Valid(rec.Doc) {
				continue
			}
			cp := append(json.RawMessage(nil), rec.Doc...)
			s.applyPut(rec.C, rec.ID, cp)
		case "del":
			if rec.C == "" || rec.ID == "" {
				continue
			}
			s.applyDelete(rec.C, rec.ID)
		}
	}
}

func trimLine(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\r' || b[len(b)-1] == ' ' || b[len(b)-1] == '\t') {
		b = b[:len(b)-1]
	}
	for len(b) > 0 && (b[0] == ' ' || b[0] == '\t') {
		b = b[1:]
	}
	return b
}

func (s *Store) applyPut(colName, id string, doc json.RawMessage) {
	col := s.cols[colName]
	if col == nil {
		col = newCollection()
		s.cols[colName] = col
	}
	if _, exists := col.docs[id]; !exists {
		col.order = append(col.order, id)
	}
	col.docs[id] = doc
}

func (s *Store) applyDelete(colName, id string) {
	col := s.cols[colName]
	if col == nil {
		return
	}
	if _, exists := col.docs[id]; !exists {
		return
	}
	delete(col.docs, id)
	for i, existing := range col.order {
		if existing == id {
			col.order = append(col.order[:i], col.order[i+1:]...)
			break
		}
	}
}

// Put inserts or replaces a document in a collection.
func (s *Store) Put(colName, id string, v any) error {
	if colName == "" || id == "" {
		return errors.New("store: collection and id are required")
	}
	raw, err := toRaw(v)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("store: closed")
	}
	line, err := json.Marshal(record{C: colName, Op: "put", ID: id, Doc: raw})
	if err != nil {
		return fmt.Errorf("store: encode record: %w", err)
	}
	line = append(line, '\n')
	if _, err := s.file.Write(line); err != nil {
		return fmt.Errorf("store: write: %w", err)
	}
	_ = s.file.Sync()
	s.applyPut(colName, id, raw)
	s.lines++
	if s.lines > compactThreshold*2 {
		if err := s.compactLocked(); err != nil {
			return err
		}
	}
	return nil
}

func toRaw(v any) (json.RawMessage, error) {
	switch vv := v.(type) {
	case json.RawMessage:
		if !json.Valid(vv) {
			return nil, errors.New("store: document is not valid JSON")
		}
		return append(json.RawMessage(nil), vv...), nil
	case []byte:
		if !json.Valid(vv) {
			return nil, errors.New("store: document is not valid JSON")
		}
		return append(json.RawMessage(nil), vv...), nil
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("store: encode document: %w", err)
		}
		return b, nil
	}
}

// Delete removes a document from a collection. Deleting a missing document is
// a no-op (no record is appended).
func (s *Store) Delete(colName, id string) error {
	if colName == "" || id == "" {
		return errors.New("store: collection and id are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("store: closed")
	}
	col := s.cols[colName]
	if col == nil {
		return nil
	}
	if _, exists := col.docs[id]; !exists {
		return nil
	}
	line, err := json.Marshal(record{C: colName, Op: "del", ID: id})
	if err != nil {
		return fmt.Errorf("store: encode record: %w", err)
	}
	line = append(line, '\n')
	if _, err := s.file.Write(line); err != nil {
		return fmt.Errorf("store: write: %w", err)
	}
	_ = s.file.Sync()
	s.applyDelete(colName, id)
	s.lines++
	return nil
}

// Get returns a copy of the document, if present.
func (s *Store) Get(colName, id string) (json.RawMessage, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	col := s.cols[colName]
	if col == nil {
		return nil, false
	}
	doc, ok := col.docs[id]
	if !ok {
		return nil, false
	}
	return append(json.RawMessage(nil), doc...), true
}

// List returns copies of every document in insertion order.
func (s *Store) List(colName string) []json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	col := s.cols[colName]
	if col == nil {
		return []json.RawMessage{}
	}
	out := make([]json.RawMessage, 0, len(col.order))
	for _, id := range col.order {
		doc, ok := col.docs[id]
		if !ok {
			continue
		}
		out = append(out, append(json.RawMessage(nil), doc...))
	}
	return out
}

// Len reports the number of documents in a collection.
func (s *Store) Len(colName string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	col := s.cols[colName]
	if col == nil {
		return 0
	}
	return len(col.docs)
}

// Compact rewrites db.ant as a snapshot of the current documents.
func (s *Store) Compact() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	return s.compactLocked()
}

func (s *Store) compactLocked() error {
	if s.file == nil {
		return nil
	}
	tmp := s.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("store: compact open: %w", err)
	}
	_ = os.Chmod(tmp, 0o600)

	fail := func(err error) error {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}

	w := bufio.NewWriter(f)
	names := make([]string, 0, len(s.cols))
	for name, col := range s.cols {
		if len(col.order) > 0 {
			names = append(names, name)
		}
	}
	sort.Strings(names)

	count := 0
	for _, name := range names {
		col := s.cols[name]
		for _, id := range col.order {
			doc, ok := col.docs[id]
			if !ok {
				continue
			}
			line, err := json.Marshal(record{C: name, Op: "put", ID: id, Doc: doc})
			if err != nil {
				return fail(fmt.Errorf("store: compact encode: %w", err))
			}
			if _, err := w.Write(line); err != nil {
				return fail(fmt.Errorf("store: compact write: %w", err))
			}
			if err := w.WriteByte('\n'); err != nil {
				return fail(fmt.Errorf("store: compact write: %w", err))
			}
			count++
		}
	}
	if err := w.Flush(); err != nil {
		return fail(fmt.Errorf("store: compact flush: %w", err))
	}
	if err := f.Sync(); err != nil {
		return fail(fmt.Errorf("store: compact sync: %w", err))
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("store: compact close: %w", err)
	}

	_ = s.file.Close()
	s.file = nil
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		// Try to restore the append handle so the store stays usable.
		if rf, rerr := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); rerr == nil {
			s.file = rf
		}
		return fmt.Errorf("store: compact rename: %w", err)
	}
	_ = os.Chmod(s.path, 0o600)
	rf, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("store: reopen after compact: %w", err)
	}
	s.file = rf
	s.lines = count
	return nil
}

// Close compacts the store into a snapshot and releases the file handle.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	var err error
	if s.file != nil {
		err = s.compactLocked()
		if s.file != nil {
			if cerr := s.file.Close(); err == nil {
				err = cerr
			}
			s.file = nil
		}
	}
	s.closed = true
	return err
}
