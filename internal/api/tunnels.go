package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"logos/internal/model"
	"logos/internal/store"
)

func (c *Core) listTunnelsRaw() []model.Tunnel {
	raws := c.store.List(store.ColTunnels)
	out := make([]model.Tunnel, 0, len(raws))
	for _, raw := range raws {
		var t model.Tunnel
		if err := json.Unmarshal(raw, &t); err != nil || t.ID == "" {
			continue
		}
		out = append(out, t)
	}
	return out
}

func (c *Core) getTunnel(id string) (model.Tunnel, error) {
	raw, ok := c.store.Get(store.ColTunnels, id)
	if !ok {
		return model.Tunnel{}, fmt.Errorf("tunnel not found: %s", id)
	}
	var t model.Tunnel
	if err := json.Unmarshal(raw, &t); err != nil {
		return model.Tunnel{}, fmt.Errorf("tunnel decode: %w", err)
	}
	return t, nil
}

func (c *Core) putTunnel(t model.Tunnel) error {
	return c.store.Put(store.ColTunnels, t.ID, t)
}

// ListTunnels returns stored tunnels merged with live manager status and
// connection counts.
func (c *Core) ListTunnels() []model.Tunnel {
	out := c.listTunnelsRaw()
	for i := range out {
		state, conns, lastErr := c.tunnels.Status(out[i].ID)
		if state != "" {
			out[i].State = state
		}
		out[i].Connections = conns
		if lastErr != "" {
			out[i].Error = lastErr
		} else if out[i].State != "error" {
			out[i].Error = ""
		}
	}
	if out == nil {
		out = []model.Tunnel{}
	}
	return out
}

// CreateTunnel validates a tunnel request, persists a stopped definition and
// audits/emits it. It never starts the listener.
func (c *Core) CreateTunnel(req model.TunnelRequest) (model.Tunnel, error) {
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	listen := strings.TrimSpace(req.ListenAddr)
	target := strings.TrimSpace(req.TargetAddr)

	switch kind {
	case "socks5":
		if listen == "" {
			listen = "127.0.0.1:1080"
		}
	case "forward":
		if listen == "" {
			listen = "127.0.0.1:13306"
		}
		if target == "" {
			return model.Tunnel{}, errors.New("forward tunnel requires targetAddr")
		}
	case "listen":
		if listen == "" {
			listen = "0.0.0.0:4455"
		}
	default:
		return model.Tunnel{}, fmt.Errorf("invalid tunnel kind: %s", req.Kind)
	}

	c.dataMu.Lock()
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = fmt.Sprintf("%s %s", strings.ToUpper(kind), listen)
	}
	t := model.Tunnel{
		ID:         c.newID("tun-", store.ColTunnels),
		Name:       name,
		Kind:       kind,
		SessionID:  strings.TrimSpace(req.SessionID),
		ListenAddr: listen,
		TargetAddr: target,
		Upstream:   strings.TrimSpace(req.Upstream),
		State:      "stopped",
		CreatedAt:  time.Now().UnixMilli(),
	}
	err := c.putTunnel(t)
	c.dataMu.Unlock()
	if err != nil {
		return model.Tunnel{}, err
	}

	summary := fmt.Sprintf("%s %s %s", kind, listen, target)
	c.auditEvent("human", "tunnel.create", t.SessionID, strings.TrimSpace(summary), true, nil)
	c.emit("tunnel", "create", fmt.Sprintf("新建隧道 %s", t.Name), true, map[string]any{
		"tunnelId":   t.ID,
		"listenAddr": t.ListenAddr,
	})
	return t, nil
}

// startTunnelInternal starts the live tunnel and persists the resulting
// state/error without auditing/emitting.
func (c *Core) startTunnelInternal(t model.Tunnel) (model.Tunnel, error) {
	nt, err := c.tunnels.Start(t)
	if err != nil {
		c.dataMu.Lock()
		t.State = "error"
		t.Error = err.Error()
		t.Connections = 0
		_ = c.putTunnel(t)
		c.dataMu.Unlock()
		return t, err
	}

	if nt.ID == "" {
		nt.ID = t.ID
	}
	if nt.Name == "" {
		nt.Name = t.Name
	}
	if nt.Kind == "" {
		nt.Kind = t.Kind
	}
	if nt.SessionID == "" {
		nt.SessionID = t.SessionID
	}
	if nt.ListenAddr == "" {
		nt.ListenAddr = t.ListenAddr
	}
	if nt.TargetAddr == "" {
		nt.TargetAddr = t.TargetAddr
	}
	if nt.Upstream == "" {
		nt.Upstream = t.Upstream
	}
	if nt.CreatedAt == 0 {
		nt.CreatedAt = t.CreatedAt
	}
	if nt.State == "" {
		nt.State = "running"
	}
	nt.Error = ""

	c.dataMu.Lock()
	err = c.putTunnel(nt)
	c.dataMu.Unlock()
	if err != nil {
		return nt, err
	}
	return nt, nil
}

// StartTunnel starts a stored tunnel, persisting state/error.
func (c *Core) StartTunnel(id string) error {
	id = strings.TrimSpace(id)
	t, err := c.getTunnel(id)
	if err != nil {
		return err
	}
	nt, err := c.startTunnelInternal(t)
	if err != nil {
		c.auditEvent("human", "tunnel.start", t.SessionID, fmt.Sprintf("%s → %v", t.Name, err), false, nil)
		c.emit("tunnel", "start", fmt.Sprintf("%s 启动失败：%v", t.Name, err), false, map[string]any{
			"tunnelId": id,
			"error":    err.Error(),
		})
		return err
	}
	c.auditEvent("human", "tunnel.start", nt.SessionID, strings.TrimSpace(nt.Name+" "+nt.ListenAddr), true, nil)
	c.emit("tunnel", "start", fmt.Sprintf("%s 已启动 %s", nt.Name, nt.ListenAddr), true, map[string]any{
		"tunnelId":   nt.ID,
		"listenAddr": nt.ListenAddr,
		"state":      nt.State,
	})
	return nil
}

func (c *Core) stopTunnelInternal(t model.Tunnel) (model.Tunnel, error) {
	c.tunnels.Stop(t.ID)
	c.dataMu.Lock()
	t.State = "stopped"
	t.Connections = 0
	t.Error = ""
	err := c.putTunnel(t)
	c.dataMu.Unlock()
	return t, err
}

// StopTunnel stops a tunnel and persists the stopped state.
func (c *Core) StopTunnel(id string) error {
	id = strings.TrimSpace(id)
	t, err := c.getTunnel(id)
	if err != nil {
		return err
	}
	nt, err := c.stopTunnelInternal(t)
	if err != nil {
		return err
	}
	c.auditEvent("human", "tunnel.stop", nt.SessionID, strings.TrimSpace(nt.Name+" "+nt.ListenAddr), true, nil)
	c.emit("tunnel", "stop", fmt.Sprintf("%s 已停止", nt.Name), true, map[string]any{"tunnelId": nt.ID})
	return nil
}

// DeleteTunnel stops (if running) and deletes a tunnel record.
func (c *Core) DeleteTunnel(id string) error {
	id = strings.TrimSpace(id)
	t, err := c.getTunnel(id)
	if err != nil {
		return err
	}
	// Stop is idempotent and also clears stale runtime entries (e.g. error).
	c.tunnels.Stop(t.ID)
	c.dataMu.Lock()
	err = c.store.Delete(store.ColTunnels, t.ID)
	c.dataMu.Unlock()
	if err != nil {
		return err
	}
	c.auditEvent("human", "tunnel.delete", t.SessionID, strings.TrimSpace(t.Name+" "+t.ListenAddr), true, nil)
	c.emit("tunnel", "delete", fmt.Sprintf("删除隧道 %s", t.Name), true, map[string]any{"tunnelId": t.ID})
	return nil
}

// PreflightTunnel probes whether a requested tunnel could bind/connect.
// Probe failures are returned as TestResult{OK:false} with a nil error.
func (c *Core) PreflightTunnel(req model.TunnelRequest) (model.TestResult, error) {
	start := time.Now()
	res, err := c.tunnels.Preflight(req)
	if err != nil {
		res = model.TestResult{OK: false, Message: err.Error(), LatencyMs: time.Since(start).Milliseconds()}
	} else if res.LatencyMs == 0 {
		res.LatencyMs = time.Since(start).Milliseconds()
	}
	summary := fmt.Sprintf("预检 %s %s", req.Kind, req.ListenAddr)
	if strings.EqualFold(req.Kind, "forward") {
		summary += " → " + req.TargetAddr
	}
	c.auditEvent("human", "tunnel.preflight", req.SessionID, strings.TrimSpace(summary), res.OK, nil)
	return res, nil
}

func dataString(data map[string]any, keys ...string) string {
	for _, k := range keys {
		v, ok := data[k]
		if !ok || v == nil {
			continue
		}
		switch vv := v.(type) {
		case string:
			if vv != "" {
				return vv
			}
		default:
			s := fmt.Sprint(vv)
			if s != "" && s != "<nil>" {
				return s
			}
		}
	}
	return ""
}

func remoteHost(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return strings.Trim(addr, "[]")
}

// onTunnelNotify receives asynchronous notifications from tunnel.Manager:
// accepted reverse connections, output and disconnects.
func (c *Core) onTunnelNotify(kind, action, text string, ok bool, data map[string]any) {
	if data == nil {
		data = map[string]any{}
	}
	switch {
	case (kind == "reverse" || kind == "bind") && action == "connected":
		tunnelID := dataString(data, "tunnelId")
		connID := dataString(data, "connID", "connId", "connid")
		remote := dataString(data, "remote")
		listenAddr := dataString(data, "listenAddr")
		if connID == "" {
			connID = randomHex(3)
		}
		sessionID := "rev-" + connID
		shellType := dataString(data, "shellType")
		if shellType == "" {
			shellType = "reverse"
			if kind == "bind" {
				shellType = "bind"
			}
		}
		originID := dataString(data, "originSessionId")

		tunnelName := ""
		if tunnelID != "" {
			if t, err := c.getTunnel(tunnelID); err == nil {
				tunnelName = t.Name
				if originID == "" && t.SessionID != "" {
					originID = t.SessionID
				}
			}
		}
		host := remoteHost(remote)
		name := "反连"
		group := tunnelName
		sessKind := "reverse"
		payload := "reverse"
		if shellType == "bind" {
			name = "正连"
			group = "正向 Shell"
			sessKind = "bind"
			payload = "bind"
		}
		// Stable shells derived from a WebShell inherit its group so a
		// conversion created from a grouped target stays next to its source.
		if originID != "" {
			if origin, oerr := c.getSession(originID); oerr == nil {
				if g := strings.TrimSpace(origin.Group); g != "" {
					group = g
				}
			}
		}
		if host != "" {
			name = host + " " + name
		}
		now := time.Now().UnixMilli()
		extra := map[string]string{
			"shellType": shellType,
			"connId":    connID,
			"remote":    remote,
		}
		if tunnelID != "" {
			extra["tunnelId"] = tunnelID
		}
		if originID != "" {
			extra["originSessionId"] = originID
		}
		sess := model.Session{
			ID:           sessionID,
			Name:         name,
			URL:          remote,
			Lang:         "shell",
			Kind:         sessKind,
			Payload:      payload,
			Encode:       "raw",
			Group:        group,
			State:        "online",
			Capabilities: []string{"exec", "pty"},
			CreatedAt:    now,
			UpdatedAt:    now,
			Extra:        extra,
		}

		c.dataMu.Lock()
		if raw, ok := c.store.Get(store.ColSessions, sessionID); ok {
			var old model.Session
			if err := json.Unmarshal(raw, &old); err == nil && old.CreatedAt != 0 {
				sess.CreatedAt = old.CreatedAt
			}
		}
		err := c.putSession(sess)
		c.dataMu.Unlock()

		summary := strings.TrimSpace(fmt.Sprintf("%s 稳定 Shell 已接入 %s", name, remote))
		if err == nil {
			c.auditEvent("system", shellType+".connected", sessionID, summary, true, nil)
			evtData := map[string]any{
				"sessionId":  sessionID,
				"tunnelId":   tunnelID,
				"connID":     connID,
				"remote":     remote,
				"listenAddr": listenAddr,
				"shellType":  shellType,
			}
			c.emit(shellType, "connected", summary, true, evtData)
		}

	case kind == "terminal" && (action == "output" || action == "data"):
		connID := dataString(data, "connID", "connId", "connid")
		out := dataString(data, "text", "output")
		if out == "" && text != "" {
			out = text
		}
		// For directly dialed bind shells tunnelId is absent; fall back to remote.
		sessionID := "rev-" + connID
		if out != "" {
			c.appendScreen(sessionID, out)
		}
		summary := truncateRunes(firstLine(out), 120)
		c.emit("terminal", "output", summary, ok, map[string]any{
			"sessionId": sessionID,
			"connId":    connID,
			"output":    out,
		})

	case (kind == "reverse" || kind == "bind") && action == "disconnected":
		connID := dataString(data, "connID", "connId", "connid")
		tunnelID := dataString(data, "tunnelId")
		sessionID := "rev-" + connID
		c.dataMu.Lock()
		sessName := sessionID
		if sess, err := c.getSession(sessionID); err == nil {
			sessName = sess.Name
			sess.State = "offline"
			sess.UpdatedAt = time.Now().UnixMilli()
			_ = c.putSession(sess)
		}
		c.dataMu.Unlock()
		summary := fmt.Sprintf("%s 稳定 Shell 已断开", sessName)
		c.auditEvent("system", kind+".disconnected", sessionID, summary, true, nil)
		c.emit(kind, "disconnected", summary, true, map[string]any{
			"sessionId": sessionID,
			"connID":    connID,
			"tunnelId":  tunnelID,
		})

	default:
		if kind == "" {
			return
		}
		c.emit(kind, action, text, ok, data)
	}
}
