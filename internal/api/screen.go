package api

import (
	"encoding/json"
	"strings"

	"logos/internal/store"
)

const (
	screenMaxBlocks = 48
	screenMaxBytes  = 64 * 1024
)

// screenBuffer is a bounded ring of terminal output blocks for one session.
type screenBuffer struct {
	blocks []string
	size   int
}

// screenDoc is the persisted representation of a session's terminal screen.
type screenDoc struct {
	Blocks []string `json:"blocks"`
}

func (b *screenBuffer) appendText(text string) {
	if text == "" {
		return
	}
	text = strings.TrimRight(text, "\n")
	if text == "" {
		return
	}
	b.blocks = append(b.blocks, text)
	b.size += len(text)

	for len(b.blocks) > screenMaxBlocks {
		b.size -= len(b.blocks[0])
		b.blocks = b.blocks[1:]
	}
	for b.size > screenMaxBytes && len(b.blocks) > 0 {
		if len(b.blocks) == 1 {
			s := b.blocks[0]
			if len(s) > screenMaxBytes {
				s = s[len(s)-screenMaxBytes:]
				b.blocks[0] = s
				b.size = len(s)
			}
			break
		}
		b.size -= len(b.blocks[0])
		b.blocks = b.blocks[1:]
	}
}

func (b *screenBuffer) tail(lines int) string {
	if lines <= 0 {
		lines = 80
	}
	if lines > 5000 {
		lines = 5000
	}
	content := strings.TrimRight(strings.Join(b.blocks, "\n"), "\n")
	if content == "" {
		return ""
	}
	parts := strings.Split(content, "\n")
	if len(parts) > lines {
		parts = parts[len(parts)-lines:]
	}
	return strings.Join(parts, "\n")
}

// loadScreenLocked returns the in-memory screen buffer, hydrating it from the
// persisted store on first use after a restart. Caller must hold c.screenMu.
func (c *Core) loadScreenLocked(sessionID string) *screenBuffer {
	if b := c.screens[sessionID]; b != nil {
		return b
	}
	if c.screens == nil {
		c.screens = map[string]*screenBuffer{}
	}
	b := &screenBuffer{}
	if c.store != nil {
		if raw, ok := c.store.Get(store.ColScreens, sessionID); ok {
			var doc screenDoc
			if err := json.Unmarshal(raw, &doc); err == nil {
				for _, blk := range doc.Blocks {
					b.appendText(blk)
				}
			}
		}
	}
	c.screens[sessionID] = b
	return b
}

// persistScreenLocked saves the bounded screen blocks so RAW screen has
// context again after the desktop app or headless process restarts.
func (c *Core) persistScreenLocked(sessionID string, b *screenBuffer) {
	if c.store == nil || sessionID == "" || b == nil {
		return
	}
	blocks := append([]string(nil), b.blocks...)
	_ = c.store.Put(store.ColScreens, sessionID, screenDoc{Blocks: blocks})
}

func (c *Core) appendScreen(sessionID, text string) {
	if sessionID == "" || text == "" {
		return
	}
	c.screenMu.Lock()
	defer c.screenMu.Unlock()
	b := c.loadScreenLocked(sessionID)
	b.appendText(text)
	c.persistScreenLocked(sessionID, b)
}

func (c *Core) readScreen(sessionID string, lines int) string {
	c.screenMu.Lock()
	defer c.screenMu.Unlock()
	b := c.loadScreenLocked(sessionID)
	return b.tail(lines)
}

func (c *Core) dropScreen(sessionID string) {
	c.screenMu.Lock()
	delete(c.screens, sessionID)
	if c.store != nil && sessionID != "" {
		_ = c.store.Delete(store.ColScreens, sessionID)
	}
	c.screenMu.Unlock()
}

// Screen returns recent terminal output (ANSI sequences preserved) for a
// session so a freshly opened real terminal can restore scrollback context.
func (c *Core) Screen(sessionID string, lines int) string {
	return c.readScreen(strings.TrimSpace(sessionID), lines)
}
