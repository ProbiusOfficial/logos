package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"logos/internal/model"
	"logos/internal/store"
)

func defaultServicePort(typ string) int {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "redis":
		return 6379
	case "mysql":
		return 3306
	case "ftp":
		return 21
	case "smb":
		return 445
	case "ssh":
		return 22
	case "memcached":
		return 11211
	case "mongodb":
		return 27017
	case "elasticsearch":
		return 9200
	default:
		return 0
	}
}

func (c *Core) listServicesRaw() []model.ServiceConn {
	raws := c.store.List(store.ColServices)
	out := make([]model.ServiceConn, 0, len(raws))
	for _, raw := range raws {
		var s model.ServiceConn
		if err := json.Unmarshal(raw, &s); err != nil || s.ID == "" {
			continue
		}
		out = append(out, s)
	}
	return out
}

func (c *Core) getService(id string) (model.ServiceConn, error) {
	raw, ok := c.store.Get(store.ColServices, id)
	if !ok {
		return model.ServiceConn{}, fmt.Errorf("service not found: %s", id)
	}
	var s model.ServiceConn
	if err := json.Unmarshal(raw, &s); err != nil {
		return model.ServiceConn{}, fmt.Errorf("service decode: %w", err)
	}
	return s, nil
}

func (c *Core) putService(s model.ServiceConn) error {
	return c.store.Put(store.ColServices, s.ID, s)
}

// ListServices returns stored service connections in insertion order.
func (c *Core) ListServices() []model.ServiceConn {
	out := c.listServicesRaw()
	if out == nil {
		out = []model.ServiceConn{}
	}
	return out
}

// SaveService creates or updates a stored internal-network service. Passwords
// are persisted but never audited.
func (c *Core) SaveService(s model.ServiceConn) (model.ServiceConn, error) {
	c.dataMu.Lock()
	now := time.Now().UnixMilli()

	s.ID = strings.TrimSpace(s.ID)
	s.Name = strings.TrimSpace(s.Name)
	s.Type = strings.ToLower(strings.TrimSpace(s.Type))
	if s.Type == "" {
		s.Type = "redis"
	}
	s.Host = strings.TrimSpace(s.Host)
	if s.Port == 0 {
		s.Port = defaultServicePort(s.Type)
	}
	if s.State == "" {
		s.State = "unknown"
	}
	if s.ID == "" {
		s.ID = c.newID("svc-", store.ColServices)
	}
	if raw, ok := c.store.Get(store.ColServices, s.ID); ok {
		var existing model.ServiceConn
		if err := json.Unmarshal(raw, &existing); err == nil {
			s.CreatedAt = existing.CreatedAt
		}
	}
	if s.CreatedAt == 0 {
		s.CreatedAt = now
	}
	s.UpdatedAt = now

	err := c.putService(s)
	c.dataMu.Unlock()
	if err != nil {
		return s, err
	}

	summary := fmt.Sprintf("%s %s %s:%d", s.Name, s.Type, s.Host, s.Port)
	c.auditEvent("human", "service.save", "", strings.TrimSpace(summary), true, nil)
	return s, nil
}

// DeleteService removes a stored service connection.
func (c *Core) DeleteService(id string) error {
	id = strings.TrimSpace(id)
	c.dataMu.Lock()
	svc, err := c.getService(id)
	if err != nil {
		c.dataMu.Unlock()
		return err
	}
	err = c.store.Delete(store.ColServices, svc.ID)
	c.dataMu.Unlock()
	if err != nil {
		return err
	}
	summary := fmt.Sprintf("%s %s %s:%d", svc.Name, svc.Type, svc.Host, svc.Port)
	c.auditEvent("human", "service.delete", "", strings.TrimSpace(summary), true, nil)
	return nil
}

// resolveServiceProxy attaches the socks5 proxy URL when the service is bound
// to a currently running socks5 tunnel.
func (c *Core) resolveServiceProxy(conn model.ServiceConn) model.ServiceConn {
	if conn.TunnelID == "" {
		return conn
	}
	t, err := c.getTunnel(conn.TunnelID)
	if err != nil || t.Kind != "socks5" {
		return conn
	}
	state, _, _ := c.tunnels.Status(t.ID)
	if state != "running" || t.ListenAddr == "" {
		return conn
	}
	extra := make(map[string]string, len(conn.Extra)+1)
	for k, v := range conn.Extra {
		extra[k] = v
	}
	extra["proxy"] = "socks5://" + t.ListenAddr
	conn.Extra = extra
	return conn
}

// TestService probes a stored service. Probe failures are returned as
// TestResult{OK:false} with a nil error; the stored state is updated.
func (c *Core) TestService(id string) (model.TestResult, error) {
	conn, err := c.getService(strings.TrimSpace(id))
	if err != nil {
		return model.TestResult{}, err
	}
	conn = c.resolveServiceProxy(conn)

	const timeout = 15 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	start := time.Now()
	res, terr := c.services.Test(ctx, conn)
	cancel()
	if terr != nil {
		res = model.TestResult{OK: false, Message: terr.Error(), LatencyMs: time.Since(start).Milliseconds()}
	} else if res.LatencyMs == 0 {
		res.LatencyMs = time.Since(start).Milliseconds()
	}

	newState := "offline"
	if res.OK {
		newState = "online"
	}
	c.dataMu.Lock()
	if cur, gerr := c.getService(conn.ID); gerr == nil {
		cur.State = newState
		cur.UpdatedAt = time.Now().UnixMilli()
		_ = c.putService(cur)
	}
	c.dataMu.Unlock()

	verdict := "失败"
	if res.OK {
		verdict = "通过"
	}
	summary := strings.TrimSpace(fmt.Sprintf("%s %s:%d 测试%s %s", conn.Name, conn.Host, conn.Port, verdict, res.Message))
	c.auditEvent("human", "service.test", "", summary, res.OK, nil)
	return res, nil
}

// CallService resolves the optional tunnel proxy and dispatches one service
// operation. Protocol failures are returned as Go errors.
func (c *Core) CallService(id, op string, params map[string]any) (model.ServiceResult, error) {
	conn, err := c.getService(strings.TrimSpace(id))
	if err != nil {
		return model.ServiceResult{}, err
	}
	op = strings.TrimSpace(op)
	if op == "" {
		return model.ServiceResult{}, errors.New("operation is required")
	}

	res, err := c.callServiceImpl(conn, op, params)
	action := fmt.Sprintf("service.%s.%s", conn.Type, op)
	summary := fmt.Sprintf("%s %s", conn.Name, op)
	if err != nil {
		c.auditEvent("human", action, "", fmt.Sprintf("%s → %v", summary, err), false, nil)
		return model.ServiceResult{}, err
	}
	c.auditEvent("human", action, "", summary, res.OK, nil)
	return res, nil
}

// callServiceImpl is the audit-free service call shared by CallService and
// the RAW endpoint (which records its own AI audit row).
func (c *Core) callServiceImpl(conn model.ServiceConn, op string, params map[string]any) (model.ServiceResult, error) {
	conn = c.resolveServiceProxy(conn)
	const timeout = 30 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	start := time.Now()
	res, err := c.services.Call(ctx, conn, op, params)
	if err != nil {
		return model.ServiceResult{}, err
	}
	if res.DurationMs == 0 {
		res.DurationMs = time.Since(start).Milliseconds()
	}
	return res, nil
}
