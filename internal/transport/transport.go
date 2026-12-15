// Package transport builds HTTP clients that optionally dial through an
// upstream SOCKS5 proxy. It never consults the process environment proxy
// variables, so requests only leave the machine along the path the user
// explicitly selected for a session.
package transport

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/proxy"
)

const (
	defaultDialTimeout = 10 * time.Second
)

// proxyConfig is the parsed form of a proxy string.
type proxyConfig struct {
	direct bool
	addr   string
	auth   *proxy.Auth
}

// parseProxy validates the proxy string. Supported forms:
//
//	"" / "direct"                  -> direct connection
//	socks5://[user:pass@]host:port -> upstream SOCKS5 (RFC 1928/1929)
func parseProxy(raw string) (proxyConfig, error) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "direct") {
		return proxyConfig{direct: true}, nil
	}
	u, err := url.Parse(s)
	if err != nil {
		return proxyConfig{}, fmt.Errorf("代理地址 %q 无效: %w", raw, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "socks5" && scheme != "socks5h" {
		return proxyConfig{}, fmt.Errorf("不支持的代理协议 %q（仅支持 socks5://，直连请留空或填 direct）", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return proxyConfig{}, fmt.Errorf("SOCKS5 代理地址 %q 缺少主机名", raw)
	}
	port := u.Port()
	if port == "" {
		return proxyConfig{}, fmt.Errorf("SOCKS5 代理地址 %q 缺少端口（形如 socks5://127.0.0.1:1080）", raw)
	}
	if u.Path != "" && u.Path != "/" {
		return proxyConfig{}, fmt.Errorf("SOCKS5 代理地址 %q 不应包含路径", raw)
	}
	cfg := proxyConfig{addr: net.JoinHostPort(host, port)}
	if u.User != nil {
		cfg.auth = &proxy.Auth{User: u.User.Username()}
		if pw, ok := u.User.Password(); ok {
			cfg.auth.Password = pw
		}
	}
	return cfg, nil
}

// newDialer builds the context-aware dial function for the given proxy and
// per-connection dial timeout. A non-positive timeout falls back to 10s.
func newDialer(cfg proxyConfig, timeout time.Duration) (func(context.Context, string, string) (net.Conn, error), error) {
	if timeout <= 0 {
		timeout = defaultDialTimeout
	}
	base := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	if cfg.direct {
		return base.DialContext, nil
	}
	d, err := proxy.SOCKS5("tcp", cfg.addr, cfg.auth, base)
	if err != nil {
		return nil, fmt.Errorf("初始化 SOCKS5 拨号器失败: %w", err)
	}
	if cd, ok := d.(proxy.ContextDialer); ok {
		return cd.DialContext, nil
	}
	// Fallback for dialers that do not expose DialContext: run Dial in a
	// goroutine so context cancellation still returns promptly.
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		type result struct {
			conn net.Conn
			err  error
		}
		ch := make(chan result, 1)
		go func() {
			c, err := d.Dial(network, addr)
			ch <- result{c, err}
		}()
		select {
		case r := <-ch:
			return r.conn, r.err
		case <-ctx.Done():
			go func() {
				if r := <-ch; r.conn != nil {
					_ = r.conn.Close()
				}
			}()
			return nil, ctx.Err()
		}
	}, nil
}

// DialContext returns a dialer that connects directly or through proxy.
// proxy is "" / "direct" for a direct connection or "socks5://[user:pass@]host:port".
func DialContext(proxy string) (func(ctx context.Context, network, addr string) (net.Conn, error), error) {
	cfg, err := parseProxy(proxy)
	if err != nil {
		return nil, err
	}
	return newDialer(cfg, defaultDialTimeout)
}

// NewHTTPClient returns an HTTP client. proxy is "" (direct), "direct" or a
// socks5://host:port URL (optionally with user:pass). The timeout is applied
// to dialing, response headers and the overall request. Environment proxies
// (HTTP_PROXY etc.) are deliberately ignored.
func NewHTTPClient(proxy string, timeout time.Duration) (*http.Client, error) {
	cfg, err := parseProxy(proxy)
	if err != nil {
		return nil, err
	}
	dial, err := newDialer(cfg, timeout)
	if err != nil {
		return nil, err
	}
	tr := &http.Transport{
		Proxy:                 nil, // never read HTTP_PROXY / HTTPS_PROXY / ALL_PROXY
		DialContext:           dial,
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	if timeout > 0 {
		tr.ResponseHeaderTimeout = timeout
	}
	client := &http.Client{Transport: tr}
	if timeout > 0 {
		client.Timeout = timeout
	}
	return client, nil
}
