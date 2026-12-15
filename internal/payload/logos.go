package payload

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"logos/internal/model"
)

const (
	logosKeySuffix = "/logos/v1"
	logosNonceSize = 12
	logosTagSize   = 16
)

// logosResponse mirrors the decrypted JSON returned by the Logos AES shell.
type logosResponse struct {
	OK      bool              `json:"ok"`
	Error   string            `json:"error"`
	Ops     []string          `json:"ops"`
	Cwd     string            `json:"cwd"`
	UID     int               `json:"uid"`
	Uname   string            `json:"uname"`
	PHP     string            `json:"php"`
	Out     string            `json:"out"`
	Err     string            `json:"err"`
	Code    int               `json:"code"`
	Entries []model.FileEntry `json:"entries"`
	Content string            `json:"content"`
	Base64  bool              `json:"base64"`
	Size    int64             `json:"size"`
	Written int64             `json:"written"`
}

// logosKey derives the raw 32-byte AES-256 key: SHA256(password + "/logos/v1").
func logosKey(password string) []byte {
	sum := sha256.Sum256([]byte(password + logosKeySuffix))
	return sum[:]
}

// encryptLogos builds base64(nonce || ciphertext || tag) for a request payload.
func encryptLogos(key, plaintext []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("初始化 AES 失败: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("初始化 GCM 失败: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("生成随机 nonce 失败: %w", err)
	}
	sealed := gcm.Seal(nil, nonce, plaintext, nil) // ciphertext || tag
	envelope := make([]byte, 0, len(nonce)+len(sealed))
	envelope = append(envelope, nonce...)
	envelope = append(envelope, sealed...)
	return base64.StdEncoding.EncodeToString(envelope), nil
}

// decryptLogos parses base64(nonce || ciphertext || tag) and opens it.
func decryptLogos(key []byte, body []byte) ([]byte, error) {
	cleaned := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		}
		return r
	}, string(body))
	raw, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil {
		return nil, fmt.Errorf("响应不是合法的 base64: %w（内容: %s）", err, bodySnippet(body))
	}
	if len(raw) < logosNonceSize+logosTagSize {
		return nil, fmt.Errorf("响应密文长度不足（%d 字节，至少需要 %d 字节）", len(raw), logosNonceSize+logosTagSize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("初始化 AES 失败: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("初始化 GCM 失败: %w", err)
	}
	nonce := raw[:logosNonceSize]
	ct := raw[logosNonceSize : len(raw)-logosTagSize]
	tag := raw[len(raw)-logosTagSize:]
	sealed := make([]byte, 0, len(ct)+len(tag))
	sealed = append(sealed, ct...)
	sealed = append(sealed, tag...)
	plain, err := gcm.Open(nil, nonce, sealed, nil)
	if err != nil {
		return nil, fmt.Errorf("响应解密失败（密码或协议不匹配）: %w", err)
	}
	return plain, nil
}

// logosRoundTrip encrypts req, POSTs it as text/plain and decrypts the JSON reply.
func (c *Client) logosRoundTrip(ctx context.Context, req map[string]any) (*logosResponse, error) {
	plain, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("请求 JSON 编码失败: %w", err)
	}
	key := logosKey(c.sess.Password)
	body, err := encryptLogos(key, plain)
	if err != nil {
		return nil, err
	}
	respBody, err := c.doPost(ctx, "text/plain", []byte(body))
	if err != nil {
		return nil, err
	}
	respPlain, err := decryptLogos(key, respBody)
	if err != nil {
		return nil, err
	}
	var resp logosResponse
	if err := json.Unmarshal(respPlain, &resp); err != nil {
		return nil, fmt.Errorf("响应 JSON 解析失败: %w（内容: %s）", err, bodySnippet(respPlain))
	}
	return &resp, nil
}

// logosCall performs one encrypted operation and converts ok:false to an error.
func (c *Client) logosCall(ctx context.Context, op string, req map[string]any) (*logosResponse, error) {
	resp, err := c.logosRoundTrip(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("logos %s 失败: %w", op, err)
	}
	if !resp.OK {
		return nil, fmt.Errorf("logos %s 失败: %s", op, nonEmpty(resp.Error, "目标返回失败但未提供错误信息"))
	}
	return resp, nil
}

func (c *Client) logosPing(ctx context.Context) (*logosResponse, error) {
	return c.logosCall(ctx, "ping", map[string]any{"op": "ping"})
}

func (c *Client) logosExec(ctx context.Context, command string) (model.ExecResult, error) {
	resp, err := c.logosCall(ctx, "exec", map[string]any{"op": "exec", "cmd": command})
	if err != nil {
		return model.ExecResult{}, err
	}
	return model.ExecResult{
		Stdout:   resp.Out,
		Stderr:   resp.Err,
		ExitCode: resp.Code,
	}, nil
}

func (c *Client) logosList(ctx context.Context, dir string) ([]model.FileEntry, error) {
	resp, err := c.logosCall(ctx, "list", map[string]any{"op": "list", "path": dir})
	if err != nil {
		return nil, err
	}
	entries := make([]model.FileEntry, 0, len(resp.Entries))
	for _, e := range resp.Entries {
		entries = append(entries, model.FileEntry{
			Name:    e.Name,
			Path:    e.Path,
			Type:    e.Type,
			Size:    e.Size,
			Perm:    e.Perm,
			ModTime: e.ModTime,
		})
	}
	return entries, nil
}

func (c *Client) logosRead(ctx context.Context, p string) ([]byte, error) {
	resp, err := c.logosCall(ctx, "read", map[string]any{"op": "read", "path": p})
	if err != nil {
		return nil, err
	}
	raw, err := decodeBase64Flexible(resp.Content)
	if err != nil {
		return nil, fmt.Errorf("logos read 失败: 响应 content 不是合法的 base64: %w", err)
	}
	return raw, nil
}

func (c *Client) logosWrite(ctx context.Context, p string, raw []byte) error {
	content := base64.StdEncoding.EncodeToString(raw)
	_, err := c.logosCall(ctx, "write", map[string]any{
		"op":      "write",
		"path":    p,
		"content": content,
		"base64":  true,
	})
	return err
}

func (c *Client) logosDelete(ctx context.Context, p string) error {
	_, err := c.logosCall(ctx, "delete", map[string]any{"op": "delete", "path": p})
	return err
}

func (c *Client) logosMkdir(ctx context.Context, p string) error {
	_, err := c.logosCall(ctx, "mkdir", map[string]any{"op": "mkdir", "path": p})
	return err
}

func (c *Client) logosRename(ctx context.Context, oldPath, newPath string) error {
	_, err := c.logosCall(ctx, "rename", map[string]any{"op": "rename", "old": oldPath, "new": newPath})
	return err
}
