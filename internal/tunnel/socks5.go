package tunnel

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	socksVersion    = 0x05
	socksAuthNone   = 0x00
	socksAuthUser   = 0x02
	socksAuthReject = 0xFF
	socksCmdConnect = 0x01

	socksATYPIPv4   = 0x01
	socksATYPDomain = 0x03
	socksATYPIPv6   = 0x04

	handshakeTimeout = 15 * time.Second
	dialTimeout      = 10 * time.Second
)

type upstreamInfo struct {
	addr    string
	user    string
	pass    string
	hasAuth bool
}

func validateUpstream(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.EqualFold(raw, "direct") {
		return nil
	}
	_, err := parseUpstream(raw)
	return err
}

func parseUpstream(raw string) (upstreamInfo, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil {
		return upstreamInfo{}, fmt.Errorf("tunnel: invalid upstream %q: %v", raw, err)
	}
	if u.Scheme != "socks5" && u.Scheme != "socks5h" {
		return upstreamInfo{}, fmt.Errorf("tunnel: unsupported upstream scheme %q (want socks5://)", u.Scheme)
	}
	if u.Host == "" {
		return upstreamInfo{}, fmt.Errorf("tunnel: invalid upstream %q: missing host", raw)
	}
	if _, _, err := net.SplitHostPort(u.Host); err != nil {
		return upstreamInfo{}, fmt.Errorf("tunnel: invalid upstream %q: %v", raw, err)
	}
	info := upstreamInfo{addr: u.Host}
	if u.User != nil {
		info.user = u.User.Username()
		if p, ok := u.User.Password(); ok {
			info.pass = p
		}
		info.hasAuth = true
	}
	return info, nil
}

// dialTarget dials target directly or through an upstream SOCKS5 proxy.
func dialTarget(ctx context.Context, upstream, target string, timeout time.Duration) (net.Conn, error) {
	if timeout <= 0 {
		timeout = dialTimeout
	}
	d := &net.Dialer{Timeout: timeout}
	upstream = strings.TrimSpace(upstream)
	if upstream == "" || strings.EqualFold(upstream, "direct") {
		return d.DialContext(ctx, "tcp", target)
	}
	info, err := parseUpstream(upstream)
	if err != nil {
		return nil, err
	}
	return dialViaUpstream(ctx, d, info, target, timeout)
}

// dialViaUpstream performs a SOCKS5 client handshake (no-auth or username /
// password, RFC 1928 + RFC 1929) and issues CONNECT for target.
func dialViaUpstream(ctx context.Context, d *net.Dialer, up upstreamInfo, target string, timeout time.Duration) (net.Conn, error) {
	conn, err := d.DialContext(ctx, "tcp", up.addr)
	if err != nil {
		return nil, fmt.Errorf("dial upstream %s: %w", up.addr, err)
	}
	ok := false
	defer func() {
		if !ok {
			_ = conn.Close()
		}
	}()

	deadline := time.Now().Add(timeout)
	if dl, has := ctx.Deadline(); has && dl.Before(deadline) {
		deadline = dl
	}
	_ = conn.SetDeadline(deadline)

	// Method negotiation.
	methods := []byte{socksAuthNone}
	if up.hasAuth {
		methods = []byte{socksAuthNone, socksAuthUser}
	}
	if _, err := conn.Write(append([]byte{socksVersion, byte(len(methods))}, methods...)); err != nil {
		return nil, fmt.Errorf("upstream greeting: %w", err)
	}
	mresp := make([]byte, 2)
	if _, err := io.ReadFull(conn, mresp); err != nil {
		return nil, fmt.Errorf("upstream greeting reply: %w", err)
	}
	if mresp[0] != socksVersion {
		return nil, fmt.Errorf("upstream invalid SOCKS version %d", mresp[0])
	}
	switch mresp[1] {
	case socksAuthNone:
	case socksAuthUser:
		if !up.hasAuth {
			return nil, errors.New("upstream requires username/password authentication")
		}
		if len(up.user) > 255 || len(up.pass) > 255 {
			return nil, errors.New("upstream credentials too long")
		}
		buf := make([]byte, 0, 3+len(up.user)+len(up.pass))
		buf = append(buf, 0x01, byte(len(up.user)))
		buf = append(buf, up.user...)
		buf = append(buf, byte(len(up.pass)))
		buf = append(buf, up.pass...)
		if _, err := conn.Write(buf); err != nil {
			return nil, fmt.Errorf("upstream auth write: %w", err)
		}
		aresp := make([]byte, 2)
		if _, err := io.ReadFull(conn, aresp); err != nil {
			return nil, fmt.Errorf("upstream auth reply: %w", err)
		}
		if aresp[1] != 0x00 {
			return nil, errors.New("upstream authentication failed")
		}
	case socksAuthReject:
		return nil, errors.New("upstream rejected all authentication methods")
	default:
		return nil, fmt.Errorf("upstream selected unsupported auth method 0x%02x", mresp[1])
	}

	// CONNECT request.
	host, portStr, err := net.SplitHostPort(target)
	if err != nil {
		return nil, fmt.Errorf("invalid target address %q: %v", target, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 0 || port > 65535 {
		return nil, fmt.Errorf("invalid target port in %q", target)
	}
	req := []byte{socksVersion, socksCmdConnect, 0x00}
	if ip := net.ParseIP(host); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			req = append(req, socksATYPIPv4)
			req = append(req, ip4...)
		} else {
			req = append(req, socksATYPIPv6)
			req = append(req, ip.To16()...)
		}
	} else {
		if host == "" || len(host) > 255 {
			return nil, fmt.Errorf("invalid target host %q", host)
		}
		req = append(req, socksATYPDomain, byte(len(host)))
		req = append(req, host...)
	}
	req = append(req, byte(port>>8), byte(port))
	if _, err := conn.Write(req); err != nil {
		return nil, fmt.Errorf("upstream connect request: %w", err)
	}

	// CONNECT reply.
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(conn, hdr); err != nil {
		return nil, fmt.Errorf("upstream connect reply: %w", err)
	}
	if hdr[0] != socksVersion {
		return nil, fmt.Errorf("upstream connect reply invalid version %d", hdr[0])
	}
	if hdr[1] != 0x00 {
		return nil, fmt.Errorf("upstream connect failed with reply code 0x%02x", hdr[1])
	}
	var skip int
	switch hdr[3] {
	case socksATYPIPv4:
		skip = 4
	case socksATYPIPv6:
		skip = 16
	case socksATYPDomain:
		lb := make([]byte, 1)
		if _, err := io.ReadFull(conn, lb); err != nil {
			return nil, fmt.Errorf("upstream connect reply address: %w", err)
		}
		skip = int(lb[0])
	default:
		return nil, fmt.Errorf("upstream connect reply invalid address type 0x%02x", hdr[3])
	}
	if _, err := io.ReadFull(conn, make([]byte, skip+2)); err != nil {
		return nil, fmt.Errorf("upstream connect reply bound address: %w", err)
	}
	_ = conn.SetDeadline(time.Time{})
	ok = true
	return conn, nil
}

func socks5ReplyFailure(c net.Conn, rep byte) {
	_, _ = c.Write([]byte{socksVersion, rep, 0x00, socksATYPIPv4, 0, 0, 0, 0, 0, 0})
}

func failureCode(err error) byte {
	if err == nil {
		return 0x01
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return 0x06
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return 0x06
	}
	if errors.Is(err, context.Canceled) {
		return 0x01
	}
	return 0x05
}

// handleSOCKS5 serves one unauthenticated SOCKS5 CONNECT client.
func (m *Manager) handleSOCKS5(live *liveTunnel, c net.Conn) error {
	_ = c.SetDeadline(time.Now().Add(handshakeTimeout))

	// Greeting: VER NMETHODS METHODS...
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(c, hdr); err != nil {
		return err
	}
	if hdr[0] != socksVersion {
		return fmt.Errorf("socks5: unsupported version %d", hdr[0])
	}
	methods := make([]byte, int(hdr[1]))
	if _, err := io.ReadFull(c, methods); err != nil {
		return err
	}
	noAuth := false
	for _, meth := range methods {
		if meth == socksAuthNone {
			noAuth = true
			break
		}
	}
	if !noAuth {
		_, _ = c.Write([]byte{socksVersion, socksAuthReject})
		return errors.New("socks5: client does not offer no-auth method")
	}
	if _, err := c.Write([]byte{socksVersion, socksAuthNone}); err != nil {
		return err
	}

	// Request: VER CMD RSV ATYP DST.ADDR DST.PORT
	req := make([]byte, 4)
	if _, err := io.ReadFull(c, req); err != nil {
		return err
	}
	if req[0] != socksVersion {
		socks5ReplyFailure(c, 0x01)
		return fmt.Errorf("socks5: unsupported request version %d", req[0])
	}
	var host string
	switch req[3] {
	case socksATYPIPv4:
		b := make([]byte, 4)
		if _, err := io.ReadFull(c, b); err != nil {
			return err
		}
		host = net.IP(b).String()
	case socksATYPIPv6:
		b := make([]byte, 16)
		if _, err := io.ReadFull(c, b); err != nil {
			return err
		}
		host = net.IP(b).String()
	case socksATYPDomain:
		lb := make([]byte, 1)
		if _, err := io.ReadFull(c, lb); err != nil {
			return err
		}
		if lb[0] == 0 {
			socks5ReplyFailure(c, 0x01)
			return errors.New("socks5: empty domain name")
		}
		b := make([]byte, int(lb[0]))
		if _, err := io.ReadFull(c, b); err != nil {
			return err
		}
		host = string(b)
	default:
		socks5ReplyFailure(c, 0x08)
		return fmt.Errorf("socks5: unsupported address type 0x%02x", req[3])
	}
	pb := make([]byte, 2)
	if _, err := io.ReadFull(c, pb); err != nil {
		return err
	}
	port := int(binary.BigEndian.Uint16(pb))

	if req[1] != socksCmdConnect {
		socks5ReplyFailure(c, 0x07)
		return fmt.Errorf("socks5: unsupported command 0x%02x", req[1])
	}

	target := net.JoinHostPort(host, strconv.Itoa(port))
	dialCtx, cancel := context.WithTimeout(live.ctx, dialTimeout)
	remote, err := dialTarget(dialCtx, live.tunnel.Upstream, target, dialTimeout)
	cancel()
	if err != nil {
		socks5ReplyFailure(c, failureCode(err))
		return fmt.Errorf("socks5: dial %s: %w", target, err)
	}
	if !m.trackConn(live, remote) {
		_ = remote.Close()
		return nil
	}
	defer m.untrackConn(live, remote)
	defer remote.Close()

	// Success reply: 05 00 00 01 0.0.0.0 0
	_ = c.SetDeadline(time.Time{})
	if _, err := c.Write([]byte{socksVersion, 0x00, 0x00, socksATYPIPv4, 0, 0, 0, 0, 0, 0}); err != nil {
		return err
	}
	relay(c, remote)
	return nil
}
