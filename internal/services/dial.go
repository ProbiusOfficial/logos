package services

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/proxy"

	"logos/internal/model"
)

// defaultPorts maps service types to their well-known default TCP ports.
func defaultPort(typ string) int {
	switch typ {
	case "redis":
		return 6379
	case "mysql":
		return 3306
	case "ftp":
		return 21
	case "ssh":
		return 22
	case "smb":
		return 445
	case "memcached":
		return 11211
	case "mongodb":
		return 27017
	case "elasticsearch":
		return 9200
	}
	return 0
}

// serviceAddr builds the host:port address for a connection. Port 0 selects
// the protocol default; a host that already contains "host:port" is honoured
// when Port is 0.
func serviceAddr(conn model.ServiceConn, typ string) (string, error) {
	host := strings.TrimSpace(conn.Host)
	if host == "" {
		return "", errors.New("缺少主机地址")
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	port := conn.Port
	if port == 0 {
		if h, p, err := net.SplitHostPort(host); err == nil && p != "" {
			_ = h
			if _, perr := strconv.Atoi(p); perr == nil {
				return host, nil
			}
		}
		port = defaultPort(typ)
		if port == 0 {
			return "", errors.New("缺少端口")
		}
	} else if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if port < 1 || port > 65535 {
		return "", fmt.Errorf("端口超出范围: %d", port)
	}
	return net.JoinHostPort(host, strconv.Itoa(port)), nil
}

// proxyInfo is the parsed form of a socks5://[user:pass@]host:port proxy URL.
type proxyInfo struct {
	Addr    string
	User    string
	Pass    string
	HasAuth bool
}

// parseProxyURL parses a SOCKS5 proxy URL. Only socks5:// (and socks5h://)
// schemes are accepted; anything else is rejected rather than silently
// connecting directly.
func parseProxyURL(raw string) (*proxyInfo, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("代理地址为空")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("代理地址无效: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "socks5" && scheme != "socks5h" {
		return nil, fmt.Errorf("不支持的代理协议 %q（仅支持 socks5://）", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return nil, fmt.Errorf("代理地址缺少主机: %q", raw)
	}
	port := u.Port()
	if port == "" {
		port = "1080"
	}
	if _, err := strconv.Atoi(port); err != nil {
		return nil, fmt.Errorf("代理端口无效: %q", port)
	}
	info := &proxyInfo{Addr: net.JoinHostPort(host, port)}
	if u.User != nil {
		info.User = u.User.Username()
		info.Pass, _ = u.User.Password()
		info.HasAuth = info.User != "" || info.Pass != ""
	}
	return info, nil
}

// dialer abstracts direct and SOCKS5-proxied TCP dialing.
type dialer struct {
	direct *net.Dialer
	socks  proxy.Dialer
}

// newDialer builds a dialer for conn. conn.Extra["proxy"] may be empty,
// "direct", or a socks5://[user:pass@]host:port URL. All TCP connections made
// by the protocol clients (including FTP passive data connections and MySQL
// connections) go through the returned dialer.
func newDialer(conn model.ServiceConn, timeout time.Duration) (*dialer, error) {
	if timeout <= 0 {
		timeout = callTimeout
	}
	direct := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}

	raw := ""
	if conn.Extra != nil {
		raw = strings.TrimSpace(conn.Extra["proxy"])
	}
	if raw == "" || strings.EqualFold(raw, "direct") || strings.EqualFold(raw, "none") {
		return &dialer{direct: direct}, nil
	}

	info, err := parseProxyURL(raw)
	if err != nil {
		return nil, err
	}
	var auth *proxy.Auth
	if info.HasAuth {
		auth = &proxy.Auth{User: info.User, Password: info.Pass}
	}
	sd, err := proxy.SOCKS5("tcp", info.Addr, auth, direct)
	if err != nil {
		return nil, fmt.Errorf("初始化 SOCKS5 代理失败: %w", err)
	}
	return &dialer{direct: direct, socks: sd}, nil
}

// DialContext dials network/addr, through the SOCKS5 proxy when configured.
func (d *dialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if d.socks == nil {
		return d.direct.DialContext(ctx, network, addr)
	}
	if cd, ok := d.socks.(proxy.ContextDialer); ok {
		return cd.DialContext(ctx, network, addr)
	}
	// Fallback for proxy.Dialer implementations without context support.
	type outcome struct {
		conn net.Conn
		err  error
	}
	ch := make(chan outcome, 1)
	go func() {
		c, err := d.socks.Dial(network, addr)
		ch <- outcome{c, err}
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
}

// remainingTimeout returns the time remaining before ctx's deadline, capped
// at max. It is used to derive driver timeouts that never outlive the call.
func remainingTimeout(ctx context.Context, max time.Duration) time.Duration {
	if ctx != nil {
		if dl, ok := ctx.Deadline(); ok {
			d := time.Until(dl)
			if d < max {
				if d <= 0 {
					return time.Millisecond
				}
				return d
			}
		}
	}
	return max
}

// deadlineConn enforces the context deadline on every Read/Write and closes
// the underlying connection when the context is cancelled. It is used where
// the client library cannot be handed a context per I/O call (FTP, Memcached).
type deadlineConn struct {
	net.Conn
	deadline time.Time
	stop     chan struct{}
	once     sync.Once
}

func wrapConnWithContext(ctx context.Context, c net.Conn) net.Conn {
	if ctx == nil {
		ctx = context.Background()
	}
	dl, ok := ctx.Deadline()
	if !ok {
		dl = time.Now().Add(callTimeout)
	}
	w := &deadlineConn{Conn: c, deadline: dl, stop: make(chan struct{})}
	if ctx.Done() != nil {
		go func() {
			select {
			case <-ctx.Done():
				_ = c.Close()
			case <-w.stop:
			}
		}()
	}
	return w
}

func (w *deadlineConn) Read(p []byte) (int, error) {
	_ = w.Conn.SetReadDeadline(w.deadline)
	return w.Conn.Read(p)
}

func (w *deadlineConn) Write(p []byte) (int, error) {
	_ = w.Conn.SetWriteDeadline(w.deadline)
	return w.Conn.Write(p)
}

func (w *deadlineConn) Close() error {
	w.once.Do(func() { close(w.stop) })
	return w.Conn.Close()
}
