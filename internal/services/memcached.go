package services

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"

	"logos/internal/model"
)

// memcachedDial opens a raw TCP connection to Memcached (optionally through
// the SOCKS5 proxy) with context deadlines applied to all reads/writes.
func memcachedDial(ctx context.Context, conn model.ServiceConn) (net.Conn, *bufio.Reader, error) {
	addr, err := serviceAddr(conn, "memcached")
	if err != nil {
		return nil, nil, err
	}
	d, err := newDialer(conn, callTimeout)
	if err != nil {
		return nil, nil, err
	}
	raw, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, nil, fmt.Errorf("Memcached 连接失败: %w", err)
	}
	c := wrapConnWithContext(ctx, raw)
	return c, bufio.NewReader(c), nil
}

// readMemcachedLine reads one CRLF-terminated line and strips the terminator.
func readMemcachedLine(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func memcachedVersion(ctx context.Context, conn model.ServiceConn) (string, error) {
	c, r, err := memcachedDial(ctx, conn)
	if err != nil {
		return "", err
	}
	defer c.Close()
	if _, err := io.WriteString(c, "version\r\n"); err != nil {
		return "", fmt.Errorf("Memcached 发送 version 失败: %w", err)
	}
	line, err := readMemcachedLine(r)
	if err != nil {
		return "", fmt.Errorf("Memcached 读取 version 响应失败: %w", err)
	}
	if strings.HasPrefix(line, "VERSION ") {
		return strings.TrimSpace(strings.TrimPrefix(line, "VERSION ")), nil
	}
	return "", fmt.Errorf("Memcached 返回异常: %q", line)
}

func memcachedStats(ctx context.Context, conn model.ServiceConn) (map[string]string, error) {
	c, r, err := memcachedDial(ctx, conn)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if _, err := io.WriteString(c, "stats\r\n"); err != nil {
		return nil, fmt.Errorf("Memcached 发送 stats 失败: %w", err)
	}
	stats := make(map[string]string)
	for {
		line, err := readMemcachedLine(r)
		if err != nil {
			return nil, fmt.Errorf("Memcached 读取 stats 响应失败: %w", err)
		}
		if line == "END" {
			break
		}
		if strings.HasPrefix(line, "ERROR") || strings.HasPrefix(line, "CLIENT_ERROR") || strings.HasPrefix(line, "SERVER_ERROR") {
			return nil, fmt.Errorf("Memcached 返回错误: %s", line)
		}
		if strings.HasPrefix(line, "STAT ") {
			rest := strings.TrimPrefix(line, "STAT ")
			idx := strings.IndexByte(rest, ' ')
			if idx <= 0 {
				continue
			}
			stats[rest[:idx]] = rest[idx+1:]
		}
	}
	return stats, nil
}

func memcachedGet(ctx context.Context, conn model.ServiceConn, key string) (string, error) {
	if key == "" {
		return "", errors.New("缺少 key 参数")
	}
	if len(key) > 250 || strings.ContainsAny(key, " \t\r\n") {
		return "", errors.New("Memcached key 非法（不能包含空白且长度不超过 250）")
	}
	c, r, err := memcachedDial(ctx, conn)
	if err != nil {
		return "", err
	}
	defer c.Close()
	if _, err := io.WriteString(c, "get "+key+"\r\n"); err != nil {
		return "", fmt.Errorf("Memcached 发送 get 失败: %w", err)
	}
	value := ""
	for {
		line, err := readMemcachedLine(r)
		if err != nil {
			return "", fmt.Errorf("Memcached 读取 get 响应失败: %w", err)
		}
		switch {
		case line == "END":
			return value, nil
		case strings.HasPrefix(line, "VALUE "):
			fields := strings.Fields(line)
			if len(fields) < 4 {
				return "", fmt.Errorf("Memcached VALUE 响应格式异常: %q", line)
			}
			size, perr := strconv.Atoi(fields[3])
			if perr != nil || size < 0 {
				return "", fmt.Errorf("Memcached VALUE 大小无效: %q", line)
			}
			buf := make([]byte, size)
			if _, rerr := io.ReadFull(r, buf); rerr != nil {
				return "", fmt.Errorf("Memcached 读取值失败: %w", rerr)
			}
			// Consume trailing CRLF after the data block.
			if _, cerr := r.Discard(2); cerr != nil {
				return "", fmt.Errorf("Memcached 读取数据结尾失败: %w", cerr)
			}
			value = string(buf)
		case strings.HasPrefix(line, "ERROR"), strings.HasPrefix(line, "CLIENT_ERROR"), strings.HasPrefix(line, "SERVER_ERROR"):
			return "", fmt.Errorf("Memcached 返回错误: %s", line)
		default:
			return "", fmt.Errorf("Memcached 返回异常: %q", line)
		}
	}
}

func memcachedCall(ctx context.Context, conn model.ServiceConn, op string, params map[string]any) (map[string]any, error) {
	switch op {
	case "version":
		version, err := memcachedVersion(ctx, conn)
		if err != nil {
			return nil, err
		}
		return map[string]any{"version": version}, nil
	case "stats":
		stats, err := memcachedStats(ctx, conn)
		if err != nil {
			return nil, err
		}
		return map[string]any{"stats": stats}, nil
	case "get":
		key, _ := paramString(params, "key")
		value, err := memcachedGet(ctx, conn, key)
		if err != nil {
			return nil, err
		}
		return map[string]any{"value": value}, nil
	default:
		return nil, fmt.Errorf("memcached 不支持的操作: %s", op)
	}
}

func testMemcached(ctx context.Context, conn model.ServiceConn) (string, error) {
	version, err := memcachedVersion(ctx, conn)
	if err != nil {
		return "", err
	}
	if version == "" {
		return "memcached ok", nil
	}
	return "memcached " + version, nil
}
