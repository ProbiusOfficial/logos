package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"logos/internal/tunnel"
)

// httpStableConn drives a stable shell whose PTY lives behind an existing web
// port. The Go side polls the deployed PHP endpoint (op=io) carrying queued
// stdin and receiving stdout chunks, so no extra port needs to be exposed in
// either direction.
type httpStableConn struct {
	core      *Core
	connID    string
	sessionID string
	endpoint  string
	token     string
	client    *http.Client

	mu        sync.Mutex
	pending   []byte
	stop      chan struct{}
	stopped   atomic.Bool
	closeOnce sync.Once
	outOffset int64
	filter    *tunnel.StableOutputFilter
}

var errStaleStableConn = errors.New("稳定 Shell 连接已断开")

func newHTTPStableConn(c *Core, connID, sessionID, endpoint, token string) *httpStableConn {
	tr := &http.Transport{
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       30 * time.Second,
		DisableCompression:    true,
		ResponseHeaderTimeout: 12 * time.Second,
	}
	return &httpStableConn{
		core:      c,
		connID:    connID,
		sessionID: sessionID,
		endpoint:  endpoint,
		token:     token,
		client:    &http.Client{Transport: tr, Timeout: 15 * time.Second},
		stop:      make(chan struct{}),
		filter:    tunnel.NewStableOutputFilter(connID, c.dispatchStableFileFrame),
	}
}

func httpQueryURL(endpoint, query string) string {
	sep := "?"
	if strings.Contains(endpoint, "?") {
		sep = "&"
	}
	return endpoint + sep + query
}

func (h *httpStableConn) request(op, query string, body []byte, timeout time.Duration) (int, http.Header, []byte, error) {
	ctx := context.Background()
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	target := httpQueryURL(h.endpoint, "op="+op+query)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("X-Lgs-Token", h.token)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Cache-Control", "no-store")
	resp, err := h.client.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	data, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, resp.Header, data, rerr
}

// pingHTTPStable performs the deployment handshake against the web endpoint.
func pingHTTPStable(endpoint, token string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	h := &httpStableConn{
		endpoint: endpoint,
		token:    token,
		client:   &http.Client{Timeout: timeout},
	}
	status, hdr, body, err := h.request("ping", "", nil, timeout)
	if err != nil {
		return err
	}
	if status == http.StatusOK && hdr.Get("X-Lgs-Alive") != "0" && strings.TrimSpace(string(body)) == "OK" {
		return nil
	}
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		msg = fmt.Sprintf("HTTP %d", status)
	}
	return errors.New(truncateRunes(msg, 140))
}

func (h *httpStableConn) Write(data string) error {
	if h.stopped.Load() {
		return errStaleStableConn
	}
	if data == "" {
		return nil
	}
	h.mu.Lock()
	if len(h.pending)+len(data) > 8<<20 {
		h.mu.Unlock()
		return errors.New("HTTP 通道发送队列已满")
	}
	h.pending = append(h.pending, data...)
	h.mu.Unlock()
	return nil
}

func (h *httpStableConn) Resize(cols, rows int) error {
	if h.stopped.Load() {
		return errStaleStableConn
	}
	status, _, body, err := h.request("resize", fmt.Sprintf("&cols=%d&rows=%d", cols, rows), nil, 5*time.Second)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", status)
		}
		return errors.New(truncateRunes(msg, 120))
	}
	return nil
}

func (h *httpStableConn) Close() {
	h.closeOnce.Do(func() {
		h.stopped.Store(true)
		close(h.stop)
		_, _, _, _ = h.request("close", "", nil, 800*time.Millisecond)
	})
}

func (h *httpStableConn) fail(reason string) {
	h.closeOnce.Do(func() {
		h.stopped.Store(true)
		close(h.stop)
		go h.core.markHTTPStableDead(h, reason)
	})
}

func (h *httpStableConn) run() {
	fails := 0
	for {
		if h.stopped.Load() {
			return
		}
		select {
		case <-h.stop:
			return
		default:
		}
		h.mu.Lock()
		stdin := h.pending
		h.pending = nil
		h.mu.Unlock()

		status, hdr, body, err := h.request("io", fmt.Sprintf("&off=%d&wait=80", h.outOffset), stdin, 8*time.Second)
		if err != nil {
			if h.stopped.Load() {
				return
			}
			fails++
			if fails >= 4 {
				h.fail("HTTP 通道连接中断: " + err.Error())
				return
			}
			select {
			case <-h.stop:
				return
			case <-time.After(120 * time.Millisecond):
			}
			continue
		}
		alive := hdr.Get("X-Lgs-Alive")
		if status != http.StatusOK || alive == "0" {
			msg := strings.TrimSpace(string(body))
			if msg == "" {
				msg = fmt.Sprintf("HTTP %d", status)
			}
			h.fail("HTTP 通道代理不可用: " + msg)
			return
		}
		fails = 0
		if off := hdr.Get("X-Lgs-Offset"); off != "" {
			if n, perr := strconv.ParseInt(off, 10, 64); perr == nil && n >= 0 {
				h.outOffset = n
			}
		}
		if len(body) > 0 {
			if out := h.filter.Feed(body); len(out) > 0 {
				h.core.emitHTTPStableOutput(h.sessionID, h.connID, string(out))
			}
		}
	}
}

func (c *Core) emitHTTPStableOutput(sessionID, connID, out string) {
	if out == "" {
		return
	}
	if sessionID != "" {
		c.appendScreen(sessionID, out)
	}
	summary := truncateRunes(firstLine(out), 120)
	c.emit("terminal", "output", summary, true, map[string]any{
		"sessionId": sessionID,
		"connId":    connID,
		"output":    out,
	})
}

// markHTTPStableDead flips an HTTP-channel shell session offline after the
// remote web endpoint stops answering or the worker exits.
func (c *Core) markHTTPStableDead(h *httpStableConn, reason string) {
	c.httpMu.Lock()
	if cur := c.httpConns[h.connID]; cur == h {
		delete(c.httpConns, h.connID)
	}
	c.httpMu.Unlock()
	if h.sessionID == "" {
		return
	}
	c.dataMu.Lock()
	sess, err := c.getSession(h.sessionID)
	changed := false
	if err == nil && sess.State != "offline" {
		sess.State = "offline"
		sess.UpdatedAt = time.Now().UnixMilli()
		_ = c.putSession(sess)
		changed = true
	}
	c.dataMu.Unlock()
	if changed {
		c.auditEvent("system", "session.offline", h.sessionID,
			fmt.Sprintf("%s HTTP 通道已断开：%s", sess.Name, truncateRunes(reason, 120)), false, nil)
		c.emit("session", "offline", fmt.Sprintf("%s HTTP 通道已断开，请重新建立", sess.Name), false, map[string]any{
			"sessionId": h.sessionID,
			"connId":    h.connID,
			"reason":    reason,
		})
	}
}

func (c *Core) getHTTPStableConn(connID string) *httpStableConn {
	c.httpMu.Lock()
	defer c.httpMu.Unlock()
	return c.httpConns[connID]
}

func (c *Core) closeHTTPStableConn(connID string) {
	if strings.TrimSpace(connID) == "" {
		return
	}
	c.httpMu.Lock()
	h := c.httpConns[connID]
	delete(c.httpConns, connID)
	c.httpMu.Unlock()
	if h != nil {
		go h.Close()
	}
}

func (c *Core) closeAllHTTPStableConns() {
	c.httpMu.Lock()
	conns := make([]*httpStableConn, 0, len(c.httpConns))
	for id, h := range c.httpConns {
		conns = append(conns, h)
		delete(c.httpConns, id)
	}
	c.httpMu.Unlock()
	var wg sync.WaitGroup
	for _, h := range conns {
		wg.Add(1)
		go func(conn *httpStableConn) {
			defer wg.Done()
			conn.Close()
		}(h)
	}
	wg.Wait()
}
