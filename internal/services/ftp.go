package services

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"path"
	"strings"
	"time"

	"github.com/jlaffaye/ftp"

	"logos/internal/model"
)

const (
	ftpDefaultMaxBytes = 262144
	ftpHardMaxBytes    = 32 * 1024 * 1024
)

// ftpConnect dials and logs into an FTP server. Every control and passive data
// connection is made through our SOCKS5-aware dialer and is bounded by ctx.
func ftpConnect(ctx context.Context, conn model.ServiceConn) (*ftp.ServerConn, error) {
	addr, err := serviceAddr(conn, "ftp")
	if err != nil {
		return nil, err
	}
	d, err := newDialer(conn, callTimeout)
	if err != nil {
		return nil, err
	}
	dialFn := func(_, address string) (net.Conn, error) {
		c, derr := d.DialContext(ctx, "tcp", address)
		if derr != nil {
			return nil, derr
		}
		return wrapConnWithContext(ctx, c), nil
	}
	c, err := ftp.Dial(addr,
		ftp.DialWithDialFunc(dialFn),
		ftp.DialWithTimeout(remainingTimeout(ctx, 10*time.Second)),
	)
	if err != nil {
		return nil, fmt.Errorf("FTP 连接失败: %w", err)
	}
	user, pass := conn.Username, conn.Password
	if user == "" {
		user = "anonymous"
		if pass == "" {
			pass = "anonymous@"
		}
	}
	if err := c.Login(user, pass); err != nil {
		_ = c.Quit()
		return nil, fmt.Errorf("FTP 登录失败: %w", err)
	}
	return c, nil
}

func ftpCall(ctx context.Context, conn model.ServiceConn, op string, params map[string]any) (map[string]any, error) {
	switch op {
	case "pwd":
		return ftpPwd(ctx, conn)
	case "ls":
		return ftpLs(ctx, conn, params)
	case "read":
		return ftpRead(ctx, conn, params)
	case "write":
		return ftpWrite(ctx, conn, params)
	case "delete":
		return ftpDelete(ctx, conn, params)
	case "mkdir":
		return ftpMkdir(ctx, conn, params)
	default:
		return nil, fmt.Errorf("ftp 不支持的操作: %s", op)
	}
}

func testFTP(ctx context.Context, conn model.ServiceConn) (string, error) {
	c, err := ftpConnect(ctx, conn)
	if err != nil {
		return "", err
	}
	defer func() { _ = c.Quit() }()
	if _, err := c.CurrentDir(); err != nil {
		return "", fmt.Errorf("FTP 探活失败: %w", err)
	}
	return "ftp login ok", nil
}

func ftpPwd(ctx context.Context, conn model.ServiceConn) (map[string]any, error) {
	c, err := ftpConnect(ctx, conn)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Quit() }()
	pwd, err := c.CurrentDir()
	if err != nil {
		return nil, fmt.Errorf("FTP 获取当前目录失败: %w", err)
	}
	return map[string]any{"path": pwd}, nil
}

// resolveFTPPath resolves p against cwd using slash semantics. An empty p (or
// ".") resolves to cwd; absolute paths are cleaned.
func resolveFTPPath(cwd, p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "." {
		if cwd == "" {
			return "/"
		}
		return path.Clean(cwd)
	}
	if strings.HasPrefix(p, "/") {
		return path.Clean(p)
	}
	if cwd == "" {
		cwd = "/"
	}
	return path.Clean(path.Join(cwd, p))
}

func joinFTPPath(base, name string) string {
	if strings.HasPrefix(name, "/") {
		return path.Clean(name)
	}
	if base == "" {
		base = "/"
	}
	return path.Clean(path.Join(base, name))
}

func ftpLs(ctx context.Context, conn model.ServiceConn, params map[string]any) (map[string]any, error) {
	reqPath, _ := paramString(params, "path")
	c, err := ftpConnect(ctx, conn)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Quit() }()

	cwd, err := c.CurrentDir()
	if err != nil {
		return nil, fmt.Errorf("FTP 获取当前目录失败: %w", err)
	}
	listPath := strings.TrimSpace(reqPath)
	if listPath == "" {
		listPath = cwd
	}
	entries, err := c.List(listPath)
	if err != nil {
		return nil, fmt.Errorf("FTP 列目录失败: %w", err)
	}
	full := resolveFTPPath(cwd, reqPath)
	out := make([]model.FileEntry, 0, len(entries))
	for _, e := range entries {
		if e == nil || e.Name == "." || e.Name == ".." {
			continue
		}
		typ := "file"
		switch e.Type {
		case ftp.EntryTypeFolder:
			typ = "dir"
		case ftp.EntryTypeLink:
			typ = "link"
		}
		modTime := ""
		if !e.Time.IsZero() {
			modTime = e.Time.Format("2006-01-02 15:04:05")
		}
		out = append(out, model.FileEntry{
			Name:    e.Name,
			Path:    joinFTPPath(full, e.Name),
			Type:    typ,
			Size:    int64(e.Size),
			Perm:    e.Type.String(),
			ModTime: modTime,
		})
	}
	return map[string]any{
		"path":    full,
		"entries": out,
	}, nil
}

func ftpRead(ctx context.Context, conn model.ServiceConn, params map[string]any) (map[string]any, error) {
	p, _ := paramString(params, "path")
	if strings.TrimSpace(p) == "" {
		return nil, errors.New("缺少 path 参数")
	}
	maxBytes := paramInt(params, "maxBytes", ftpDefaultMaxBytes)
	if maxBytes <= 0 {
		maxBytes = ftpDefaultMaxBytes
	}
	if maxBytes > ftpHardMaxBytes {
		maxBytes = ftpHardMaxBytes
	}

	c, err := ftpConnect(ctx, conn)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Quit() }()
	resp, err := c.Retr(p)
	if err != nil {
		return nil, fmt.Errorf("FTP 下载失败: %w", err)
	}
	data, readErr := io.ReadAll(io.LimitReader(resp, maxBytes+1))
	closeErr := resp.Close()
	if readErr != nil {
		return nil, fmt.Errorf("FTP 读取文件失败: %w", readErr)
	}
	if closeErr != nil && len(data) == 0 {
		// Closing a response only fails when the transfer status was not OK.
		return nil, fmt.Errorf("FTP 下载未完成: %w", closeErr)
	}
	if int64(len(data)) > maxBytes {
		data = data[:maxBytes]
	}
	content, b64 := encodeContent(data)
	return map[string]any{
		"content": content,
		"base64":  b64,
		"size":    len(data),
		"sha256":  sha256Hex(data),
	}, nil
}

func ftpWrite(ctx context.Context, conn model.ServiceConn, params map[string]any) (map[string]any, error) {
	p, _ := paramString(params, "path")
	if strings.TrimSpace(p) == "" {
		return nil, errors.New("缺少 path 参数")
	}
	content, _ := paramString(params, "content")
	var data []byte
	if paramBool(params, "base64", false) {
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(content))
		if err != nil {
			return nil, fmt.Errorf("content 不是有效的 base64: %w", err)
		}
		data = decoded
	} else {
		data = []byte(content)
	}

	c, err := ftpConnect(ctx, conn)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Quit() }()
	if err := c.Stor(p, bytes.NewReader(data)); err != nil {
		return nil, fmt.Errorf("FTP 上传失败: %w", err)
	}
	return map[string]any{"written": len(data)}, nil
}

func ftpDelete(ctx context.Context, conn model.ServiceConn, params map[string]any) (map[string]any, error) {
	p, _ := paramString(params, "path")
	if strings.TrimSpace(p) == "" {
		return nil, errors.New("缺少 path 参数")
	}
	c, err := ftpConnect(ctx, conn)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Quit() }()

	if entry, getErr := c.GetEntry(p); getErr == nil && entry != nil && entry.Type == ftp.EntryTypeFolder {
		if err := c.RemoveDirRecur(p); err != nil {
			return nil, fmt.Errorf("FTP 删除目录失败: %w", err)
		}
		return map[string]any{}, nil
	}
	if derr := c.Delete(p); derr == nil {
		return map[string]any{}, nil
	} else if rerr := c.RemoveDirRecur(p); rerr != nil {
		return nil, fmt.Errorf("FTP 删除失败（文件: %v；目录: %v）", derr, rerr)
	}
	return map[string]any{}, nil
}

func ftpMkdir(ctx context.Context, conn model.ServiceConn, params map[string]any) (map[string]any, error) {
	p, _ := paramString(params, "path")
	if strings.TrimSpace(p) == "" {
		return nil, errors.New("缺少 path 参数")
	}
	c, err := ftpConnect(ctx, conn)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Quit() }()
	if err := c.MakeDir(p); err != nil {
		return nil, fmt.Errorf("FTP 创建目录失败: %w", err)
	}
	return map[string]any{}, nil
}
