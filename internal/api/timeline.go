package api

import (
	"strings"

	"logos/internal/model"
)

// ListTimeline returns audit rows newest first. actor == "" returns all
// actors, otherwise it matches the lowercase actor exactly. limit <= 0
// defaults to 200 and is capped at 1000.
func (c *Core) ListTimeline(limit int, actor string) []model.TimelineEvent {
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}
	actor = strings.ToLower(strings.TrimSpace(actor))
	if c.audit == nil {
		return []model.TimelineEvent{}
	}
	out := c.audit.List(limit, actor)
	if out == nil {
		out = []model.TimelineEvent{}
	}
	return out
}

// RawLog returns the AI actor slice of the timeline.
func (c *Core) RawLog(limit int) []model.TimelineEvent {
	return c.ListTimeline(limit, "ai")
}
