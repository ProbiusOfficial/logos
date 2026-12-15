// Package payload implements WebShell protocol adapters for Logos.
//
// Supported protocols (Lang=php, Kind=webshell):
//   - mini_raw / mini_base64 / mini_obf: one-line PHP shells driven by a single
//     POST parameter whose value is raw/base64/reversed-base64 PHP code.
//   - logos: AES-256-GCM request/response shell (see docs/CONTRACT.md §4.1).
package payload

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"logos/internal/model"
	"logos/internal/transport"
)

const (
	defaultTimeout   = 30 * time.Second
	defaultUserAgent = "Logos/0.1"
	maxResponseBytes = 32 << 20 // 32 MB response cap
	miniMarkerBegin  = "LOGOS_JSON_BEGIN"
	miniMarkerEnd    = "LOGOS_JSON_END"
)

// Options configures a payload client.
type Options struct {
	HTTPClient *http.Client
	Timeout    time.Duration
	UserAgent  string
}

// Client talks to one webshell using its payload protocol.
type Client struct {
	sess    model.Session
	opts    Options
	http    *http.Client
	timeout time.Duration
	ua      string
	adapter Adapter
	// bridgeOS caches the OS name detected for the command-channel file
	// bridge (linux / windows) on this client instance.
	bridgeOSName string
}

// NewClient creates a payload client for a session.
func NewClient(sess model.Session, opts Options) (*Client, error) {
	lang := strings.ToLower(strings.TrimSpace(sess.Lang))
	switch lang {
	case "php":
	case "jsp":
		return nil, errors.New("payload: JSP WebShell 将在后续版本支持")
	case "aspx":
		return nil, errors.New("payload: ASPX WebShell 将在后续版本支持")
	default:
		return nil, fmt.Errorf("payload: 暂不支持的语言 %q（将在后续版本支持）", sess.Lang)
	}
	if sess.Kind != "webshell" {
		return nil, fmt.Errorf("payload: 会话类型 %q 不支持该协议（仅支持 webshell，reverse 等将在后续版本支持）", sess.Kind)
	}
	if sess.Payload == "full" {
		return nil, errors.New("payload: 功能木马（full）不提供远程协议客户端，将在后续版本支持")
	}
	if sess.Payload == "" {
		return nil, errors.New("payload: 未配置 payload 类型（支持 mini_raw / mini_base64 / mini_obf / logos / cmd_get / cmd_post）")
	}
	adapter, ok := lookupAdapter(sess.Payload)
	if !ok {
		return nil, fmt.Errorf("payload: 不支持的 payload 类型 %q（支持 mini_raw / mini_base64 / mini_obf / logos / cmd_get / cmd_post）", sess.Payload)
	}
	if strings.TrimSpace(sess.URL) == "" {
		return nil, errors.New("payload: 会话 URL 为空")
	}
	u, err := url.Parse(strings.TrimSpace(sess.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("payload: 会话 URL %q 无效（需要 http:// 或 https:// 地址）", sess.URL)
	}
	sess.URL = strings.TrimSpace(sess.URL)
	if adapter.RequiresPassword() && sess.Password == "" {
		return nil, fmt.Errorf("payload: %s 协议需要设置密码", adapter.ID())
	}
	if strings.TrimSpace(sess.Param) == "" {
		sess.Param = adapter.DefaultParam()
	}

	timeout := opts.Timeout
	httpClient := opts.HTTPClient
	if httpClient == nil {
		if timeout <= 0 {
			timeout = defaultTimeout
		}
		httpClient, err = transport.NewHTTPClient(sess.Proxy, timeout)
		if err != nil {
			return nil, fmt.Errorf("payload: 构建 HTTP 客户端失败: %w", err)
		}
	} else if timeout < 0 {
		timeout = 0
	}
	ua := strings.TrimSpace(opts.UserAgent)
	if ua == "" {
		ua = defaultUserAgent
	}
	return &Client{
		sess:    sess,
		opts:    opts,
		http:    httpClient,
		timeout: timeout,
		ua:      ua,
		adapter: adapter,
	}, nil
}

func isMini(payload string) bool {
	return payload == "mini_raw" || payload == "mini_base64" || payload == "mini_obf"
}

// withTimeout applies Options.Timeout (if any) on top of the caller context.
func (c *Client) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c.timeout > 0 {
		return context.WithTimeout(ctx, c.timeout)
	}
	return context.WithCancel(ctx)
}

// doPost sends one POST request and returns the body of a 200 response.
// Non-200 statuses, oversized bodies and transport failures are wrapped into
// readable Chinese errors.
func (c *Client) doPost(ctx context.Context, contentType string, body []byte) ([]byte, error) {
	ctx, cancel := c.withTimeout(ctx)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.sess.URL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("构造请求失败: %w", err)
	}
	req.Header.Set("User-Agent", c.ua)
	for k, v := range c.sess.Headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", contentType)

	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			if c.timeout > 0 {
				return nil, fmt.Errorf("请求超时（%s）: %w", c.timeout, err)
			}
			return nil, fmt.Errorf("请求超时: %w", err)
		}
		if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			return nil, fmt.Errorf("请求已取消: %w", err)
		}
		return nil, fmt.Errorf("请求发送失败: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}
	if len(data) > maxResponseBytes {
		return nil, fmt.Errorf("响应体超过上限 %d MB", maxResponseBytes>>20)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("目标返回 HTTP %d: %s", resp.StatusCode, bodySnippet(data))
	}
	return data, nil
}

// Test probes the target and reports latency and basic capabilities. Probe
// failures are reported via TestResult{OK:false} with a nil error.
func (c *Client) Test(ctx context.Context) (model.TestResult, error) {
	start := time.Now()
	msg, err := c.adapter.Test(ctx, c)
	lat := time.Since(start).Milliseconds()
	if err != nil {
		return model.TestResult{OK: false, LatencyMs: lat, Message: err.Error()}, nil
	}
	caps := append([]string(nil), c.adapter.Capabilities()...)
	if c.cmdBridgeEnabled() {
		caps = []string{"exec", "file", "file:cmd"}
	}
	return model.TestResult{
		OK:           true,
		LatencyMs:    lat,
		Capabilities: caps,
		Message:      msg,
	}, nil
}

// Exec runs a command on the target and returns stdout/stderr/exit code.
func (c *Client) Exec(ctx context.Context, command string) (model.ExecResult, error) {
	start := time.Now()
	res, err := c.adapter.Exec(ctx, c, command)
	if err != nil {
		return model.ExecResult{}, err
	}
	res.Command = command
	res.DurationMs = time.Since(start).Milliseconds()
	return res, nil
}

// List returns directory entries. An empty path lists the PHP process cwd.
func (c *Client) List(ctx context.Context, dir string) ([]model.FileEntry, error) {
	entries, err := c.adapter.List(ctx, c, dir)
	if err != nil {
		return nil, err
	}
	if entries == nil {
		entries = []model.FileEntry{}
	}
	return entries, nil
}

// Read reads a remote file. UTF-8 text without NUL bytes is returned as text
// (Base64=false); anything else is returned as canonical base64 (Base64=true).
// Size and SHA256 always describe the raw bytes.
func (c *Client) Read(ctx context.Context, p string) (model.FileContent, error) {
	if strings.TrimSpace(p) == "" {
		return model.FileContent{}, errors.New("payload: 读取路径为空")
	}
	raw, err := c.adapter.Read(ctx, c, p)
	if err != nil {
		return model.FileContent{}, err
	}
	return buildFileContent(p, raw), nil
}

// Write writes content to a remote file. When base64Flag is true, content is
// base64 text that is decoded before writing; otherwise content is written as
// raw UTF-8 bytes. Parent directories are created automatically.
func (c *Client) Write(ctx context.Context, p, content string, base64Flag bool) error {
	if strings.TrimSpace(p) == "" {
		return errors.New("payload: 写入路径为空")
	}
	var raw []byte
	if base64Flag {
		decoded, err := decodeBase64Flexible(content)
		if err != nil {
			return fmt.Errorf("payload: 写入内容不是合法的 base64: %w", err)
		}
		raw = decoded
	} else {
		raw = []byte(content)
	}
	return c.adapter.Write(ctx, c, p, raw)
}

// Delete removes a remote file or directory tree.
func (c *Client) Delete(ctx context.Context, p string) error {
	if strings.TrimSpace(p) == "" {
		return errors.New("payload: 删除路径为空")
	}
	return c.adapter.Delete(ctx, c, p)
}

// Mkdir creates a remote directory recursively. Existing directories are OK.
func (c *Client) Mkdir(ctx context.Context, p string) error {
	if strings.TrimSpace(p) == "" {
		return errors.New("payload: 目录路径为空")
	}
	return c.adapter.Mkdir(ctx, c, p)
}

// Rename moves/renames a remote path.
func (c *Client) Rename(ctx context.Context, oldPath, newPath string) error {
	if strings.TrimSpace(oldPath) == "" || strings.TrimSpace(newPath) == "" {
		return errors.New("payload: 重命名路径为空")
	}
	return c.adapter.Rename(ctx, c, oldPath, newPath)
}

// buildFileContent converts raw file bytes into model.FileContent.
func buildFileContent(p string, raw []byte) model.FileContent {
	sum := sha256.Sum256(raw)
	fc := model.FileContent{
		Path:   p,
		Name:   pathBase(p),
		Size:   int64(len(raw)),
		SHA256: hex.EncodeToString(sum[:]),
	}
	if utf8.Valid(raw) && bytes.IndexByte(raw, 0) < 0 {
		fc.Content = string(raw)
		fc.Base64 = false
	} else {
		fc.Content = base64.StdEncoding.EncodeToString(raw)
		fc.Base64 = true
	}
	return fc
}

func pathBase(p string) string {
	norm := strings.ReplaceAll(p, `\`, "/")
	base := path.Base(norm)
	if base == "." || base == "/" || base == "" {
		return p
	}
	return base
}

// decodeBase64Flexible tolerates whitespace/newlines and missing padding.
func decodeBase64Flexible(s string) ([]byte, error) {
	cleaned := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		}
		return r
	}, s)
	if data, err := base64.StdEncoding.DecodeString(cleaned); err == nil {
		return data, nil
	}
	if data, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(cleaned, "=")); err == nil {
		return data, nil
	}
	return nil, errors.New("base64 解码失败")
}

// bodySnippet returns a short single-line preview of a response body for
// error messages.
func bodySnippet(data []byte) string {
	const maxRunes = 200
	s := strings.TrimSpace(string(data))
	if s == "" {
		return "（空响应）"
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if count >= maxRunes {
			b.WriteString("…")
			break
		}
		switch r {
		case '\r', '\n', '\t':
			b.WriteByte(' ')
		default:
			if r < 0x20 {
				b.WriteByte('.')
			} else {
				b.WriteRune(r)
			}
		}
		count++
	}
	return b.String()
}

func nonEmpty(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
