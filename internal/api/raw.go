package api

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"logos/internal/model"
	"logos/internal/payload"
)

type rawRequest struct {
	Action string          `json:"action"`
	Params json.RawMessage `json:"params"`
	Intent *model.Intent   `json:"intent"`
}

type rawResponse struct {
	OK     bool   `json:"ok"`
	Action string `json:"action"`
	Result any    `json:"result"`
	Error  string `json:"error"`
}

type rawSessionSummary struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	URL   string `json:"url"`
	Lang  string `json:"lang"`
	State string `json:"state"`
}

type rawOutcome struct {
	result  any
	text    string
	ok      bool
	errMsg  string
	session string
	data    map[string]any
}

func writeRawJSON(w http.ResponseWriter, status int, resp rawResponse) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(resp)
}

// RawHandler returns the local RAW takeover HTTP handler (POST /raw).
func (c *Core) RawHandler() http.Handler {
	return http.HandlerFunc(c.handleRaw)
}

func (c *Core) handleRaw(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if p != "/raw" && !strings.HasPrefix(p, "/raw/") {
		writeRawJSON(w, http.StatusNotFound, rawResponse{OK: false, Result: nil, Error: "not found"})
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeRawJSON(w, http.StatusMethodNotAllowed, rawResponse{OK: false, Result: nil, Error: "method not allowed"})
		return
	}

	c.rawMu.Lock()
	enabled := c.rawEnabled && c.rawToken != ""
	token := c.rawToken
	c.rawMu.Unlock()
	if !enabled || token == "" {
		writeRawJSON(w, http.StatusForbidden, rawResponse{OK: false, Result: nil, Error: "raw takeover is not enabled"})
		return
	}

	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	const bearer = "Bearer "
	supplied := ""
	if len(authz) > len(bearer) && strings.EqualFold(authz[:len(bearer)], bearer) {
		supplied = strings.TrimSpace(authz[len(bearer):])
	}
	if supplied == "" || subtle.ConstantTimeCompare([]byte(supplied), []byte(token)) != 1 {
		writeRawJSON(w, http.StatusUnauthorized, rawResponse{OK: false, Result: nil, Error: "invalid token"})
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		writeRawJSON(w, http.StatusBadRequest, rawResponse{OK: false, Result: nil, Error: "failed to read request body"})
		return
	}
	var req rawRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeRawJSON(w, http.StatusBadRequest, rawResponse{OK: false, Result: nil, Error: "invalid request body"})
		return
	}
	req.Action = strings.TrimSpace(req.Action)
	if req.Action == "" {
		writeRawJSON(w, http.StatusBadRequest, rawResponse{OK: false, Result: nil, Error: "missing action"})
		return
	}

	out := c.dispatchRaw(req)
	ok := out.ok && out.errMsg == ""
	summary := out.text
	if !ok {
		if out.text != "" {
			summary = out.text + " → " + out.errMsg
		} else {
			summary = out.errMsg
		}
		if summary == "" {
			summary = "failed"
		}
	}
	summary = truncateRunes(summary, 300)
	if ok && summary == "" {
		summary = req.Action
	}

	// Every RAW action is audited as actor=ai and pushed as a raw event. The
	// structured Result only goes to the HTTP response, never the event bus.
	c.auditEvent("ai", req.Action, out.session, summary, ok, req.Intent)
	c.emit("raw", req.Action, summary, ok, out.data)
	if req.Action == "exec-visible" {
		if ok && out.session != "" {
			c.emit("session", "state", fmt.Sprintf("会话 %s 在线", out.session), true, map[string]any{
				"sessionId": out.session,
				"state":     "online",
			})
		}
		if c.GetSettings().AIMode == "visible" {
			c.emitRawExecTerminal(req, out, ok)
		}
	}

	if ok {
		writeRawJSON(w, http.StatusOK, rawResponse{OK: true, Action: req.Action, Result: out.result, Error: ""})
		return
	}
	writeRawJSON(w, http.StatusOK, rawResponse{OK: false, Action: req.Action, Result: nil, Error: out.errMsg})
}

func decodeRawParams(raw json.RawMessage, v any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if err := json.Unmarshal(trimmed, v); err != nil {
		return fmt.Errorf("invalid params: %w", err)
	}
	return nil
}

// emitRawExecTerminal mirrors a RAW exec-visible call into the same terminal
// event stream used by manual execution, so visible mode shows the command
// block and its output directly in the tool's terminal view.
func (c *Core) emitRawExecTerminal(req rawRequest, out rawOutcome, ok bool) {
	var p struct {
		SessionID string `json:"sessionId"`
		Command   string `json:"command"`
	}
	if err := decodeRawParams(req.Params, &p); err != nil {
		return
	}
	sid := strings.TrimSpace(out.session)
	if sid == "" {
		sid = strings.TrimSpace(p.SessionID)
	}
	if sid == "" || strings.TrimSpace(p.Command) == "" {
		return
	}
	data := map[string]any{
		"sessionId": sid,
		"command":   p.Command,
		"ai":        true,
	}
	if ok {
		for k, v := range out.data {
			data[k] = v
		}
		c.emit("terminal", "exec", out.text, true, data)
		return
	}
	data["exitCode"] = -1
	data["error"] = out.errMsg
	c.emit("terminal", "exec", out.text, false, data)
}

func failRaw(base, session string, err error) rawOutcome {
	if err == nil {
		err = errors.New("failed")
	}
	return rawOutcome{ok: false, text: base, session: session, errMsg: err.Error()}
}

func (c *Core) rawSessionSummaries() []rawSessionSummary {
	sessions := c.ListSessions()
	out := make([]rawSessionSummary, 0, len(sessions))
	for _, s := range sessions {
		out = append(out, rawSessionSummary{
			ID:    s.ID,
			Name:  s.Name,
			URL:   s.URL,
			Lang:  s.Lang,
			State: s.State,
		})
	}
	return out
}

func (c *Core) rawPayload(sessionID string, timeout time.Duration) (model.Session, *payload.Client, context.Context, context.CancelFunc, error) {
	sess, err := c.getSession(strings.TrimSpace(sessionID))
	if err != nil {
		return model.Session{}, nil, nil, nil, err
	}
	client, ctx, cancel, err := c.newPayloadClient(sess, timeout)
	if err != nil {
		return model.Session{}, nil, nil, nil, err
	}
	return sess, client, ctx, cancel, nil
}

func (c *Core) dispatchRaw(req rawRequest) rawOutcome {
	switch req.Action {
	case "health":
		mode := c.GetSettings().AIMode
		text := fmt.Sprintf("mode=%s · 自由接管", mode)
		return rawOutcome{
			ok: true,
			result: map[string]any{
				"mode":     mode,
				"version":  c.version,
				"sessions": c.rawSessionSummaries(),
			},
			text: text,
			data: map[string]any{"mode": mode},
		}

	case "screen":
		var p struct {
			SessionID string `json:"sessionId"`
			Lines     int    `json:"lines"`
		}
		if err := decodeRawParams(req.Params, &p); err != nil {
			return failRaw("screen", "", err)
		}
		lines := p.Lines
		if lines <= 0 {
			lines = 80
		}
		output := c.readScreen(p.SessionID, lines)
		return rawOutcome{
			ok:      true,
			result:  map[string]any{"sessionId": p.SessionID, "output": output},
			text:    fmt.Sprintf("screen %d 行", lines),
			session: p.SessionID,
			data:    map[string]any{"sessionId": p.SessionID, "lines": lines},
		}

	case "exec-visible":
		var p struct {
			SessionID string `json:"sessionId"`
			Command   string `json:"command"`
		}
		if err := decodeRawParams(req.Params, &p); err != nil {
			return failRaw("exec-visible", "", err)
		}
		base := fmt.Sprintf("exec-visible %s", truncateRunes(firstLine(p.Command), 60))
		if strings.TrimSpace(p.Command) == "" {
			return failRaw(base, p.SessionID, errors.New("command is empty"))
		}
		sess, err := c.getSession(strings.TrimSpace(p.SessionID))
		if err != nil {
			return failRaw(base, p.SessionID, err)
		}
		if sess.Kind == "reverse" {
			return failRaw(base, sess.ID, errors.New("reverse shell 请使用 WriteSession"))
		}
		if sess.Kind != "webshell" {
			return failRaw(base, sess.ID, fmt.Errorf("session kind %q does not support exec", sess.Kind))
		}
		res, err := c.execOnSession(sess, p.Command)
		if err != nil {
			return failRaw(base, sess.ID, err)
		}
		// A successful RAW exec proves the session is reachable; keep the
		// persisted state in sync instead of leaving it stale/offline.
		c.markSessionOnline(sess.ID)
		summary := firstLine(res.Stdout)
		if summary == "" {
			summary = fmt.Sprintf("exit %d", res.ExitCode)
		}
		summary = truncateRunes(summary, 60)
		text := fmt.Sprintf("%s → %s（%.2fs", firstLine(p.Command), summary, float64(res.DurationMs)/1000.0)
		if req.Intent != nil && strings.TrimSpace(req.Intent.Evidence) != "" {
			text += " · 意图 " + strings.TrimSpace(req.Intent.Evidence)
		}
		text += "）"
		return rawOutcome{
			ok:      true,
			result:  res,
			text:    text,
			session: sess.ID,
			data: map[string]any{
				"sessionId":  sess.ID,
				"command":    p.Command,
				"exitCode":   res.ExitCode,
				"durationMs": res.DurationMs,
				"stdout":     res.Stdout,
				"stderr":     res.Stderr,
				"ai":         true,
			},
		}

	case "file.list":
		var p struct {
			SessionID string `json:"sessionId"`
			Path      string `json:"path"`
		}
		if err := decodeRawParams(req.Params, &p); err != nil {
			return failRaw("file.list", "", err)
		}
		base := fmt.Sprintf("file.list %s", p.Path)
		sess, client, ctx, cancel, err := c.rawPayload(p.SessionID, fileTimeout)
		if err != nil {
			return failRaw(base, p.SessionID, err)
		}
		entries, err := client.List(ctx, p.Path)
		cancel()
		if err != nil {
			return failRaw(base, sess.ID, err)
		}
		if entries == nil {
			entries = []model.FileEntry{}
		}
		return rawOutcome{
			ok:      true,
			result:  entries,
			text:    fmt.Sprintf("%s → %d 项", base, len(entries)),
			session: sess.ID,
			data:    map[string]any{"sessionId": sess.ID, "path": p.Path, "count": len(entries)},
		}

	case "file.read":
		var p struct {
			SessionID string `json:"sessionId"`
			Path      string `json:"path"`
		}
		if err := decodeRawParams(req.Params, &p); err != nil {
			return failRaw("file.read", "", err)
		}
		base := fmt.Sprintf("file.read %s", p.Path)
		sess, client, ctx, cancel, err := c.rawPayload(p.SessionID, fileTimeout)
		if err != nil {
			return failRaw(base, p.SessionID, err)
		}
		fc, err := client.Read(ctx, p.Path)
		cancel()
		if err != nil {
			return failRaw(base, sess.ID, err)
		}
		return rawOutcome{
			ok:      true,
			result:  fc,
			text:    fmt.Sprintf("%s → %d B", base, fc.Size),
			session: sess.ID,
			data:    map[string]any{"sessionId": sess.ID, "path": p.Path, "size": fc.Size},
		}

	case "file.write":
		var p struct {
			SessionID string `json:"sessionId"`
			Path      string `json:"path"`
			Content   string `json:"content"`
			Base64    bool   `json:"base64"`
		}
		if err := decodeRawParams(req.Params, &p); err != nil {
			return failRaw("file.write", "", err)
		}
		base := fmt.Sprintf("file.write %s", p.Path)
		sess, client, ctx, cancel, err := c.rawPayload(p.SessionID, fileTimeout)
		if err != nil {
			return failRaw(base, p.SessionID, err)
		}
		err = client.Write(ctx, p.Path, p.Content, p.Base64)
		cancel()
		if err != nil {
			return failRaw(base, sess.ID, err)
		}
		return rawOutcome{
			ok:      true,
			result:  map[string]any{"written": true},
			text:    base,
			session: sess.ID,
			data:    map[string]any{"sessionId": sess.ID, "path": p.Path},
		}

	case "file.delete":
		var p struct {
			SessionID string `json:"sessionId"`
			Path      string `json:"path"`
		}
		if err := decodeRawParams(req.Params, &p); err != nil {
			return failRaw("file.delete", "", err)
		}
		base := fmt.Sprintf("file.delete %s", p.Path)
		sess, client, ctx, cancel, err := c.rawPayload(p.SessionID, fileTimeout)
		if err != nil {
			return failRaw(base, p.SessionID, err)
		}
		err = client.Delete(ctx, p.Path)
		cancel()
		if err != nil {
			return failRaw(base, sess.ID, err)
		}
		return rawOutcome{
			ok:      true,
			result:  map[string]any{"deleted": true},
			text:    base,
			session: sess.ID,
			data:    map[string]any{"sessionId": sess.ID, "path": p.Path},
		}

	case "file.mkdir":
		var p struct {
			SessionID string `json:"sessionId"`
			Path      string `json:"path"`
		}
		if err := decodeRawParams(req.Params, &p); err != nil {
			return failRaw("file.mkdir", "", err)
		}
		base := fmt.Sprintf("file.mkdir %s", p.Path)
		sess, client, ctx, cancel, err := c.rawPayload(p.SessionID, fileTimeout)
		if err != nil {
			return failRaw(base, p.SessionID, err)
		}
		err = client.Mkdir(ctx, p.Path)
		cancel()
		if err != nil {
			return failRaw(base, sess.ID, err)
		}
		return rawOutcome{
			ok:      true,
			result:  map[string]any{"created": true},
			text:    base,
			session: sess.ID,
			data:    map[string]any{"sessionId": sess.ID, "path": p.Path},
		}

	case "session.save":
		var s model.Session
		if err := decodeRawParams(req.Params, &s); err != nil {
			return failRaw("session.save", "", err)
		}
		base := "session.save " + strings.TrimSpace(s.Name)
		if strings.TrimSpace(s.URL) == "" {
			return failRaw(base, s.ID, errors.New("url is required"))
		}
		saved, err := c.SaveSession(s)
		if err != nil {
			return failRaw(base, s.ID, err)
		}
		return rawOutcome{
			ok:      true,
			result:  saved,
			text:    fmt.Sprintf("session.save %s → %s", saved.Name, saved.ID),
			session: saved.ID,
			data: map[string]any{
				"sessionId": saved.ID,
				"name":      saved.Name,
				"url":       saved.URL,
				"kind":      saved.Kind,
				"payload":   saved.Payload,
			},
		}

	case "stabilize":
		var p model.StabilizeRequest
		if err := decodeRawParams(req.Params, &p); err != nil {
			return failRaw("stabilize", "", err)
		}
		base := fmt.Sprintf("stabilize %s %s:%d", p.Mode, p.Host, p.Port)
		res, err := c.StabilizeSession(p)
		if err != nil {
			return failRaw(base, strings.TrimSpace(p.SessionID), err)
		}
		// Expose each conversion step as its own RAW event so the takeover
		// feed shows progress while the agent is being deployed and dialed.
		for _, st := range res.Steps {
			c.emit("raw", "stabilize", fmt.Sprintf("stabilize %s · %s", st.Stage, st.Title), st.OK, map[string]any{
				"sessionId": strings.TrimSpace(p.SessionID),
				"stage":     st.Stage,
			})
		}
		if !res.OK {
			msg := strings.TrimSpace(res.Message)
			if msg == "" {
				msg = "stabilize failed"
			}
			return rawOutcome{ok: false, text: base, session: res.Source.ID, errMsg: msg}
		}
		return rawOutcome{
			ok:      true,
			result:  res,
			text:    fmt.Sprintf("stabilize %s → %s (%s)", res.Mode, res.Session.ID, res.Session.URL),
			session: res.Session.ID,
			data: map[string]any{
				"sessionId":       res.Session.ID,
				"sourceSessionId": res.Source.ID,
				"mode":            res.Mode,
				"tunnelId":        res.TunnelID,
				"scriptPath":      res.ScriptPath,
			},
		}

	case "session.list":
		summaries := c.rawSessionSummaries()
		return rawOutcome{
			ok:     true,
			result: summaries,
			text:   fmt.Sprintf("session.list %d 个会话", len(summaries)),
			data:   map[string]any{"count": len(summaries)},
		}

	case "session.delete":
		var p struct {
			ID        string `json:"id"`
			SessionID string `json:"sessionId"`
		}
		if err := decodeRawParams(req.Params, &p); err != nil {
			return failRaw("session.delete", "", err)
		}
		id := strings.TrimSpace(p.ID)
		if id == "" {
			id = strings.TrimSpace(p.SessionID)
		}
		if id == "" {
			return failRaw("session.delete", "", errors.New("id is required"))
		}
		base := "session.delete " + id
		if err := c.DeleteSession(id); err != nil {
			return failRaw(base, id, err)
		}
		return rawOutcome{
			ok:      true,
			result:  map[string]any{"deleted": true, "sessionId": id},
			text:    base,
			session: id,
			data:    map[string]any{"sessionId": id},
		}

	case "tunnel.delete":
		var p struct {
			ID       string `json:"id"`
			TunnelID string `json:"tunnelId"`
		}
		if err := decodeRawParams(req.Params, &p); err != nil {
			return failRaw("tunnel.delete", "", err)
		}
		id := strings.TrimSpace(p.ID)
		if id == "" {
			id = strings.TrimSpace(p.TunnelID)
		}
		if id == "" {
			return failRaw("tunnel.delete", "", errors.New("id is required"))
		}
		base := "tunnel.delete " + id
		t, err := c.getTunnel(id)
		if err != nil {
			return failRaw(base, "", err)
		}
		if err := c.DeleteTunnel(id); err != nil {
			return failRaw(base, t.SessionID, err)
		}
		return rawOutcome{
			ok:      true,
			result:  map[string]any{"deleted": true, "tunnelId": id},
			text:    base,
			session: t.SessionID,
			data:    map[string]any{"tunnelId": id, "sessionId": t.SessionID},
		}

	case "tunnel.list":
		ts := c.ListTunnels()
		return rawOutcome{
			ok:     true,
			result: ts,
			text:   fmt.Sprintf("tunnel.list %d 条", len(ts)),
			data:   map[string]any{"count": len(ts)},
		}

	case "tunnel.start":
		var p struct {
			ID string `json:"id"`
		}
		if err := decodeRawParams(req.Params, &p); err != nil {
			return failRaw("tunnel.start", "", err)
		}
		p.ID = strings.TrimSpace(p.ID)
		base := fmt.Sprintf("tunnel.start %s", p.ID)
		t, err := c.getTunnel(p.ID)
		if err != nil {
			return failRaw(base, "", err)
		}
		nt, err := c.startTunnelInternal(t)
		if err != nil {
			return failRaw(base, nt.SessionID, err)
		}
		return rawOutcome{
			ok:      true,
			result:  map[string]any{"started": true},
			text:    base,
			session: nt.SessionID,
			data:    map[string]any{"tunnelId": p.ID, "listenAddr": nt.ListenAddr},
		}

	case "tunnel.stop":
		var p struct {
			ID string `json:"id"`
		}
		if err := decodeRawParams(req.Params, &p); err != nil {
			return failRaw("tunnel.stop", "", err)
		}
		p.ID = strings.TrimSpace(p.ID)
		base := fmt.Sprintf("tunnel.stop %s", p.ID)
		t, err := c.getTunnel(p.ID)
		if err != nil {
			return failRaw(base, "", err)
		}
		nt, err := c.stopTunnelInternal(t)
		if err != nil {
			return failRaw(base, nt.SessionID, err)
		}
		return rawOutcome{
			ok:      true,
			result:  map[string]any{"stopped": true},
			text:    base,
			session: nt.SessionID,
			data:    map[string]any{"tunnelId": p.ID},
		}

	case "service.call":
		var p struct {
			ID     string         `json:"id"`
			Op     string         `json:"op"`
			Params map[string]any `json:"params"`
		}
		if err := decodeRawParams(req.Params, &p); err != nil {
			return failRaw("service.call", "", err)
		}
		p.ID = strings.TrimSpace(p.ID)
		p.Op = strings.TrimSpace(p.Op)
		base := fmt.Sprintf("service.call %s %s", p.ID, p.Op)
		conn, err := c.getService(p.ID)
		if err != nil {
			return failRaw(base, "", err)
		}
		if p.Op == "" {
			return failRaw(base, "", errors.New("operation is required"))
		}
		res, err := c.callServiceImpl(conn, p.Op, p.Params)
		if err != nil {
			return failRaw(base, "", err)
		}
		return rawOutcome{
			ok:     true,
			result: res,
			text:   base,
			data:   map[string]any{"serviceId": conn.ID, "op": p.Op},
		}

	case "plugin.invoke":
		var p struct {
			ID     string         `json:"id"`
			Action string         `json:"action"`
			Params map[string]any `json:"params"`
		}
		if err := decodeRawParams(req.Params, &p); err != nil {
			return failRaw("plugin.invoke", "", err)
		}
		p.ID = strings.TrimSpace(p.ID)
		p.Action = strings.TrimSpace(p.Action)
		base := fmt.Sprintf("plugin.invoke %s.%s", p.ID, p.Action)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		res, err := c.plugins.Invoke(ctx, p.ID, p.Action, p.Params)
		cancel()
		if err != nil {
			return failRaw(base, "", err)
		}
		if !res.OK {
			msg := res.Error
			if msg == "" {
				msg = "plugin action failed"
			}
			// The PluginResult is still returned so callers can inspect its
			// output/error fields.
			return rawOutcome{
				ok:     true,
				result: res,
				text:   base + " → " + msg,
				data:   map[string]any{"pluginId": p.ID, "action": p.Action},
			}
		}
		return rawOutcome{
			ok:     true,
			result: res,
			text:   base,
			data:   map[string]any{"pluginId": p.ID, "action": p.Action},
		}

	case "plugin.list":
		ps := c.ListPlugins()
		return rawOutcome{
			ok:     true,
			result: ps,
			text:   fmt.Sprintf("plugin.list %d 个插件", len(ps)),
			data:   map[string]any{"count": len(ps)},
		}
	}

	return rawOutcome{ok: false, errMsg: "unknown action"}
}
