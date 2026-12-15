package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"logos/internal/model"
	"logos/internal/store"
)

func (c *Core) listSessions() []model.Session {
	raws := c.store.List(store.ColSessions)
	out := make([]model.Session, 0, len(raws))
	for _, raw := range raws {
		var s model.Session
		if err := json.Unmarshal(raw, &s); err != nil || s.ID == "" {
			continue
		}
		out = append(out, s)
	}
	return out
}

func (c *Core) getSession(id string) (model.Session, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return model.Session{}, errors.New("sessionId is required")
	}
	raw, ok := c.store.Get(store.ColSessions, id)
	if !ok {
		return model.Session{}, fmt.Errorf("session not found: %s", id)
	}
	var s model.Session
	if err := json.Unmarshal(raw, &s); err != nil {
		return model.Session{}, fmt.Errorf("session decode: %w", err)
	}
	return s, nil
}

func (c *Core) putSession(s model.Session) error {
	return c.store.Put(store.ColSessions, s.ID, s)
}

// markSessionOnline promotes a session to online after a successful RAW
// command execution so the UI and subsequent RAW health calls see the real
// state. It returns true when the stored state changed.
func (c *Core) markSessionOnline(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	c.dataMu.Lock()
	defer c.dataMu.Unlock()
	cur, err := c.getSession(id)
	if err != nil || cur.State == "online" {
		return false
	}
	cur.State = "online"
	cur.UpdatedAt = time.Now().UnixMilli()
	return c.putSession(cur) == nil
}

// ListSessions returns all stored sessions in insertion order.
func (c *Core) ListSessions() []model.Session {
	out := c.listSessions()
	if out == nil {
		out = []model.Session{}
	}
	return out
}

// SaveSession creates or updates a session, applying contract defaults and
// derived fields. Passwords are persisted in db.ant but never audited or
// emitted.
func (c *Core) SaveSession(s model.Session) (model.Session, error) {
	c.dataMu.Lock()
	saved, err := c.saveSessionLocked(s)
	c.dataMu.Unlock()
	if err != nil {
		return saved, err
	}
	c.auditEvent("human", "session.save", saved.ID, fmt.Sprintf("%s %s", saved.Name, saved.URL), true, nil)
	c.emit("session", "save", fmt.Sprintf("保存会话 %s", saved.Name), true, map[string]any{
		"sessionId": saved.ID,
		"state":     saved.State,
	})
	return saved, nil
}

// PatchSession updates only user-editable session metadata (name, group,
// note) so rename/remark edits never overwrite credentials or connection
// fields. Empty names are rejected; untouched fields are preserved.
func (c *Core) PatchSession(id string, patch model.SessionPatch) (model.Session, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return model.Session{}, errors.New("sessionId is required")
	}
	c.dataMu.Lock()
	sess, err := c.getSession(id)
	if err != nil {
		c.dataMu.Unlock()
		return model.Session{}, err
	}
	changes := make([]string, 0, 3)
	if patch.Name != nil {
		name := strings.TrimSpace(*patch.Name)
		if name == "" {
			c.dataMu.Unlock()
			return model.Session{}, errors.New("name cannot be empty")
		}
		if name != sess.Name {
			sess.Name = name
			changes = append(changes, "name")
		}
	}
	if patch.Group != nil {
		group := strings.TrimSpace(*patch.Group)
		if group != sess.Group {
			sess.Group = group
			changes = append(changes, "group")
		}
	}
	if patch.Note != nil {
		note := strings.TrimSpace(*patch.Note)
		if note != sess.Note {
			sess.Note = note
			changes = append(changes, "note")
		}
	}
	if len(changes) == 0 {
		c.dataMu.Unlock()
		return sess, nil
	}
	sess.UpdatedAt = time.Now().UnixMilli()
	if err := c.putSession(sess); err != nil {
		c.dataMu.Unlock()
		return model.Session{}, err
	}
	c.dataMu.Unlock()
	summary := fmt.Sprintf("%s 更新 %s", sess.Name, strings.Join(changes, ", "))
	c.auditEvent("human", "session.patch", sess.ID, summary, true, nil)
	c.emit("session", "patch", "更新会话 "+sess.Name, true, map[string]any{
		"sessionId": sess.ID,
		"fields":    changes,
	})
	return sess, nil
}

// SetCmdBridge toggles the command-channel file bridge on cmd_get / cmd_post
// sessions. Enabling it marks capabilities exec + file + file:cmd; disabling
// returns the session to exec-only semantics.
func (c *Core) SetCmdBridge(sessionID string, enabled bool) (model.Session, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return model.Session{}, errors.New("sessionId is required")
	}
	c.dataMu.Lock()
	sess, err := c.getSession(sessionID)
	if err != nil {
		c.dataMu.Unlock()
		return model.Session{}, err
	}
	if sess.Kind != "webshell" {
		c.dataMu.Unlock()
		return model.Session{}, errors.New("仅 webshell 会话支持命令通道文件桥")
	}
	if sess.Payload != "cmd_get" && sess.Payload != "cmd_post" {
		c.dataMu.Unlock()
		return model.Session{}, fmt.Errorf("仅 cmd_get / cmd_post 命令壳支持命令通道文件桥（当前: %s）", sess.Payload)
	}
	if sess.Extra == nil {
		sess.Extra = map[string]string{}
	}
	if enabled {
		sess.Extra["cmdBridge"] = "1"
		sess.Capabilities = []string{"exec", "file", "file:cmd"}
	} else {
		delete(sess.Extra, "cmdBridge")
		sess.Capabilities = []string{"exec"}
	}
	sess.UpdatedAt = time.Now().UnixMilli()
	if err := c.putSession(sess); err != nil {
		c.dataMu.Unlock()
		return model.Session{}, err
	}
	c.dataMu.Unlock()
	state := "关闭"
	if enabled {
		state = "启用"
	}
	c.auditEvent("human", "session.bridge", sess.ID, fmt.Sprintf("%s %s命令通道文件桥", sess.Name, state), true, nil)
	c.emit("session", "bridge", fmt.Sprintf("%s %s命令通道文件桥", sess.Name, state), true, map[string]any{
		"sessionId": sess.ID,
		"enabled":   enabled,
	})
	return sess, nil
}

func (c *Core) saveSessionLocked(s model.Session) (model.Session, error) {
	now := time.Now().UnixMilli()

	s.ID = strings.TrimSpace(s.ID)
	s.Name = strings.TrimSpace(s.Name)
	s.URL = strings.TrimSpace(s.URL)
	s.Kind = strings.ToLower(strings.TrimSpace(s.Kind))
	if s.Kind == "" {
		s.Kind = "webshell"
	}
	switch s.Kind {
	case "webshell", "reverse", "bind", "listener":
	default:
		return s, fmt.Errorf("invalid session kind: %s", s.Kind)
	}
	if s.URL == "" && s.Kind != "reverse" && s.Kind != "bind" && s.Kind != "listener" {
		return s, errors.New("url is required")
	}
	if s.Lang == "" {
		s.Lang = "php"
	}
	if s.Payload == "" {
		s.Payload = "mini_raw"
	}
	if s.Param == "" {
		s.Param = "lgs"
	}
	s.Encode = encodeForPayload(s.Payload)
	if s.State == "" {
		s.State = "offline"
	}
	if s.Capabilities == nil {
		s.Capabilities = []string{}
	}
	if s.ID == "" {
		s.ID = c.newID("s-", store.ColSessions)
	}

	if raw, ok := c.store.Get(store.ColSessions, s.ID); ok {
		var existing model.Session
		if err := json.Unmarshal(raw, &existing); err == nil {
			s.CreatedAt = existing.CreatedAt
			if s.Extra == nil && existing.Extra != nil {
				s.Extra = existing.Extra
			}
		}
	}
	if s.CreatedAt == 0 {
		s.CreatedAt = now
	}
	s.UpdatedAt = now

	if err := c.putSession(s); err != nil {
		return s, err
	}
	return s, nil
}

// DeleteSession removes a session, closing its reverse connection and stopping
// tunnels bound to it (the tunnel records are kept and marked stopped).
func (c *Core) DeleteSession(id string) error {
	id = strings.TrimSpace(id)
	c.dataMu.Lock()
	sess, err := c.getSession(id)
	if err != nil {
		c.dataMu.Unlock()
		return err
	}
	related := make([]model.Tunnel, 0)
	for _, t := range c.listTunnelsRaw() {
		if t.SessionID == id {
			related = append(related, t)
		}
	}
	if err := c.store.Delete(store.ColSessions, id); err != nil {
		c.dataMu.Unlock()
		return err
	}
	for _, t := range related {
		c.tunnels.Stop(t.ID)
		t.State = "stopped"
		t.Connections = 0
		t.Error = ""
		_ = c.store.Put(store.ColTunnels, t.ID, t)
	}
	c.dataMu.Unlock()

	c.dropScreen(id)
	if sess.Kind == "reverse" || sess.Kind == "bind" {
		if connID := sess.Extra["connId"]; connID != "" {
			if sess.Extra != nil && sess.Extra["transport"] == "http" {
				c.closeHTTPStableConn(connID)
			} else {
				_ = c.tunnels.CloseConn(connID)
			}
		}
	}
	for _, t := range related {
		c.emit("tunnel", "stop", fmt.Sprintf("隧道 %s 已停止", t.Name), true, map[string]any{
			"tunnelId":  t.ID,
			"sessionId": t.SessionID,
		})
	}
	c.auditEvent("human", "session.delete", id, fmt.Sprintf("%s %s", sess.Name, sess.URL), true, nil)
	c.emit("session", "delete", fmt.Sprintf("删除会话 %s", sess.Name), true, map[string]any{"sessionId": id})
	return nil
}

// TestSession probes a webshell or reports reverse-shell liveness. Connection
// failures are returned as TestResult{OK:false} with a nil error; only a
// missing/unsupported object yields a Go error.
func (c *Core) TestSession(id string) (model.TestResult, error) {
	sess, err := c.getSession(strings.TrimSpace(id))
	if err != nil {
		return model.TestResult{}, err
	}

	if sess.Kind == "reverse" || sess.Kind == "bind" {
		if sess.State == "online" {
			label := "reverse shell"
			if sess.Kind == "bind" {
				label = "bind shell"
			}
			return model.TestResult{OK: true, Message: label + " 在线"}, nil
		}
		return model.TestResult{OK: false, Message: "连接已断开"}, nil
	}
	if sess.Kind != "webshell" {
		return model.TestResult{}, fmt.Errorf("session kind %q is not testable", sess.Kind)
	}

	start := time.Now()
	var res model.TestResult
	const timeout = 15 * time.Second
	client, ctx, cancel, cerr := c.newPayloadClient(sess, timeout)
	if cerr != nil {
		res = model.TestResult{OK: false, Message: cerr.Error(), LatencyMs: time.Since(start).Milliseconds()}
	} else {
		r, terr := client.Test(ctx)
		cancel()
		if terr != nil {
			res = model.TestResult{OK: false, Message: terr.Error(), LatencyMs: time.Since(start).Milliseconds()}
		} else {
			res = r
			if res.LatencyMs <= 0 {
				res.LatencyMs = time.Since(start).Milliseconds()
			}
		}
	}

	newState := "offline"
	if res.OK {
		if res.LatencyMs >= 1500 {
			newState = "degraded"
		} else {
			newState = "online"
		}
	}

	c.dataMu.Lock()
	if cur, gerr := c.getSession(sess.ID); gerr == nil {
		cur.State = newState
		if len(res.Capabilities) > 0 {
			cur.Capabilities = res.Capabilities
		}
		cur.UpdatedAt = time.Now().UnixMilli()
		_ = c.putSession(cur)
	}
	c.dataMu.Unlock()

	summary := fmt.Sprintf("%s 测试通过 %s", sess.Name, res.Message)
	if !res.OK {
		summary = fmt.Sprintf("%s 测试失败 %s", sess.Name, res.Message)
	}
	summary = strings.TrimSpace(summary)
	c.auditEvent("human", "session.test", sess.ID, summary, res.OK, nil)
	c.emit("session", "test", summary, res.OK, map[string]any{
		"sessionId": sess.ID,
		"state":     newState,
		"message":   res.Message,
	})
	return res, nil
}

// Exec runs a command on a webshell session, records the block in the session
// screen ring buffer, audits the command prefix and emits a terminal event.
func (c *Core) Exec(sessionID, command string) (model.ExecResult, error) {
	sessionID = strings.TrimSpace(sessionID)
	if strings.TrimSpace(command) == "" {
		return model.ExecResult{}, errors.New("command is empty")
	}
	sess, err := c.getSession(sessionID)
	if err != nil {
		return model.ExecResult{}, err
	}
	if sess.Kind == "reverse" || sess.Kind == "bind" {
		return model.ExecResult{}, errors.New("稳定 Shell 请使用 WriteSession")
	}
	if sess.Kind != "webshell" {
		return model.ExecResult{}, fmt.Errorf("session kind %q does not support exec", sess.Kind)
	}

	res, err := c.execOnSession(sess, command)
	if err != nil {
		c.auditEvent("human", "exec", sessionID, fmt.Sprintf("%s → %v", truncateRunes(command, 120), err), false, nil)
		c.emit("terminal", "exec", fmt.Sprintf("%s → %v", truncateRunes(command, 80), err), false, map[string]any{
			"sessionId": sessionID,
			"command":   command,
		})
		return model.ExecResult{}, err
	}

	ok := res.ExitCode == 0
	c.auditEvent("human", "exec", sessionID, truncateRunes(command, 120), ok, nil)
	text := fmt.Sprintf("$ %s → exit %d（%dms）", truncateRunes(firstLine(command), 80), res.ExitCode, res.DurationMs)
	c.emit("terminal", "exec", text, ok, map[string]any{
		"sessionId":  sessionID,
		"command":    command,
		"exitCode":   res.ExitCode,
		"durationMs": res.DurationMs,
	})
	return res, nil
}

// execOnSession performs the actual payload call and screen update without
// auditing/emitting, so RAW can reuse it under the AI actor.
func (c *Core) execOnSession(sess model.Session, command string) (model.ExecResult, error) {
	const timeout = 90 * time.Second
	client, ctx, cancel, err := c.newPayloadClient(sess, timeout)
	if err != nil {
		return model.ExecResult{}, err
	}
	defer cancel()

	start := time.Now()
	wrapped := false
	execCmd := command
	if sess.Extra != nil && sess.Extra["ttyWrapper"] == "script" {
		execCmd = "script -qc " + shellSingleQuote(command) + " /dev/null"
		wrapped = true
	}
	res, err := client.Exec(ctx, execCmd)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return model.ExecResult{}, err
	}
	if res.Command == "" || wrapped {
		res.Command = command
	}
	if wrapped && res.Stdout != "" {
		res.Stdout = strings.ReplaceAll(res.Stdout, "\r\n", "\n")
	}
	if res.DurationMs <= 0 {
		res.DurationMs = elapsed
	}
	if res.BlockID == "" {
		res.BlockID = "blk-" + randomHex(4)
	}

	var b strings.Builder
	b.WriteString("$ ")
	b.WriteString(command)
	b.WriteString("\n")
	if res.Stdout != "" {
		b.WriteString(res.Stdout)
	}
	if res.Stderr != "" {
		if res.Stdout != "" && !strings.HasSuffix(res.Stdout, "\n") {
			b.WriteString("\n")
		}
		b.WriteString(res.Stderr)
	}
	c.appendScreen(sess.ID, b.String())
	return res, nil
}

// WriteSession forwards stdin to an accepted reverse-shell connection.
func (c *Core) WriteSession(sessionID, data string) error {
	sess, err := c.getSession(strings.TrimSpace(sessionID))
	if err != nil {
		return err
	}
	if sess.Kind != "reverse" && sess.Kind != "bind" {
		return errors.New("webshell 会话请使用 Exec")
	}
	connID := ""
	if sess.Extra != nil {
		connID = sess.Extra["connId"]
	}
	if connID == "" {
		return errors.New("reverse session has no active connection")
	}
	if sess.Extra != nil && sess.Extra["transport"] == "http" {
		hc := c.getHTTPStableConn(connID)
		if hc == nil {
			c.markSessionOffline(sess.ID, connID)
			return errors.New("稳定 Shell 连接已断开，请在扩展面板重新建立稳定 Shell")
		}
		if err := hc.Write(data); err != nil {
			if isStaleConnErr(err) {
				c.markSessionOffline(sess.ID, connID)
				return errors.New("稳定 Shell 连接已断开，请在扩展面板重新建立稳定 Shell")
			}
			return err
		}
		return nil
	}
	if err := c.tunnels.WriteConn(connID, data); err != nil {
		if isStaleConnErr(err) {
			c.markSessionOffline(sess.ID, connID)
			return errors.New("稳定 Shell 连接已断开，请在扩展面板重新建立稳定 Shell")
		}
		return err
	}
	return nil
}

// isStaleConnErr reports whether a tunnel write failed because the runtime
// connection no longer exists (typically after a process restart).
func isStaleConnErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "not found") || strings.Contains(msg, "is closed") || strings.Contains(msg, "no active connection")
}

// markSessionOffline flips a stale reverse/bind session to offline and emits a
// session event so the UI refreshes its state badge.
func (c *Core) markSessionOffline(sessionID, connID string) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	c.dataMu.Lock()
	sess, err := c.getSession(sessionID)
	if err != nil {
		c.dataMu.Unlock()
		return
	}
	if sess.State == "offline" {
		c.dataMu.Unlock()
		return
	}
	sess.State = "offline"
	sess.UpdatedAt = time.Now().UnixMilli()
	_ = c.putSession(sess)
	c.dataMu.Unlock()
	c.auditEvent("system", "session.offline", sessionID, fmt.Sprintf("%s 稳定 Shell 连接已失效（conn %s）", sess.Name, connID), false, nil)
	c.emit("session", "offline", fmt.Sprintf("%s 稳定 Shell 已断开，请重新建立", sess.Name), false, map[string]any{
		"sessionId": sessionID,
		"connId":    connID,
	})
}
