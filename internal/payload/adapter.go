package payload

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"logos/internal/model"
)

// Adapter is one WebShell protocol implementation. New protocols are added by
// registering another adapter here instead of editing the dispatch switches in
// Client methods.
type Adapter interface {
	ID() string
	Label() string
	Capabilities() []string
	RequiresPassword() bool
	DefaultParam() string

	Test(ctx context.Context, c *Client) (string, error)
	Exec(ctx context.Context, c *Client, command string) (model.ExecResult, error)
	List(ctx context.Context, c *Client, dir string) ([]model.FileEntry, error)
	Read(ctx context.Context, c *Client, p string) ([]byte, error)
	Write(ctx context.Context, c *Client, p string, raw []byte) error
	Delete(ctx context.Context, c *Client, p string) error
	Mkdir(ctx context.Context, c *Client, p string) error
	Rename(ctx context.Context, c *Client, oldPath, newPath string) error
}

var adapterRegistry = map[string]Adapter{}

func registerAdapter(a Adapter) {
	adapterRegistry[a.ID()] = a
}

func lookupAdapter(id string) (Adapter, bool) {
	a, ok := adapterRegistry[id]
	return a, ok
}

// SupportedAdapters returns registered protocol IDs in a stable order for
// error messages and descriptors.
func SupportedAdapters() []string {
	return []string{"cmd_get", "cmd_post", "mini_raw", "mini_base64", "mini_obf", "logos"}
}

func init() {
	registerAdapter(&miniAdapter{payload: "mini_raw"})
	registerAdapter(&miniAdapter{payload: "mini_base64"})
	registerAdapter(&miniAdapter{payload: "mini_obf"})
	registerAdapter(&logosAdapter{})
	registerAdapter(&cmdAdapter{id: "cmd_get", method: "GET"})
	registerAdapter(&cmdAdapter{id: "cmd_post", method: "POST"})
}

// errFilesUnsupported is returned by exec-only adapters for file operations.
func errFilesUnsupported(id, op string) error {
	return fmt.Errorf("payload: %s 仅支持命令执行，暂不支持%s", id, op)
}

// ---------- mini_* adapter (Logos one-line shells) ----------

type miniAdapter struct {
	payload string
}

func (a *miniAdapter) ID() string             { return a.payload }
func (a *miniAdapter) Label() string          { return "一句话 · " + a.payload }
func (a *miniAdapter) Capabilities() []string { return []string{"exec", "file"} }
func (a *miniAdapter) RequiresPassword() bool { return false }
func (a *miniAdapter) DefaultParam() string   { return "lgs" }

func (a *miniAdapter) Test(ctx context.Context, c *Client) (string, error) {
	return c.miniTest(ctx)
}

func (a *miniAdapter) Exec(ctx context.Context, c *Client, command string) (model.ExecResult, error) {
	return c.miniExec(ctx, command)
}

func (a *miniAdapter) List(ctx context.Context, c *Client, dir string) ([]model.FileEntry, error) {
	return c.miniList(ctx, dir)
}

func (a *miniAdapter) Read(ctx context.Context, c *Client, p string) ([]byte, error) {
	return c.miniRead(ctx, p)
}

func (a *miniAdapter) Write(ctx context.Context, c *Client, p string, raw []byte) error {
	return c.miniWrite(ctx, p, raw)
}

func (a *miniAdapter) Delete(ctx context.Context, c *Client, p string) error {
	return c.miniDelete(ctx, p)
}

func (a *miniAdapter) Mkdir(ctx context.Context, c *Client, p string) error {
	return c.miniMkdir(ctx, p)
}

func (a *miniAdapter) Rename(ctx context.Context, c *Client, oldPath, newPath string) error {
	return c.miniRename(ctx, oldPath, newPath)
}

// ---------- logos adapter (AES-256-GCM shell) ----------

type logosAdapter struct{}

func (a *logosAdapter) ID() string             { return "logos" }
func (a *logosAdapter) Label() string          { return "Logos 专用 Shell" }
func (a *logosAdapter) Capabilities() []string { return []string{"exec", "file"} }
func (a *logosAdapter) RequiresPassword() bool { return true }
func (a *logosAdapter) DefaultParam() string   { return "lgs" }

func (a *logosAdapter) Test(ctx context.Context, c *Client) (string, error) {
	res, err := c.logosPing(ctx)
	if err != nil {
		return "", err
	}
	msg := "php " + strings.TrimSpace(res.PHP)
	if strings.TrimSpace(res.Uname) != "" {
		msg = "php " + strings.TrimSpace(res.PHP) + " · " + strings.TrimSpace(res.Uname)
	}
	if strings.TrimSpace(res.PHP) == "" {
		msg = "php logos ok"
	}
	return msg, nil
}

func (a *logosAdapter) Exec(ctx context.Context, c *Client, command string) (model.ExecResult, error) {
	return c.logosExec(ctx, command)
}

func (a *logosAdapter) List(ctx context.Context, c *Client, dir string) ([]model.FileEntry, error) {
	return c.logosList(ctx, dir)
}

func (a *logosAdapter) Read(ctx context.Context, c *Client, p string) ([]byte, error) {
	return c.logosRead(ctx, p)
}

func (a *logosAdapter) Write(ctx context.Context, c *Client, p string, raw []byte) error {
	return c.logosWrite(ctx, p, raw)
}

func (a *logosAdapter) Delete(ctx context.Context, c *Client, p string) error {
	return c.logosDelete(ctx, p)
}

func (a *logosAdapter) Mkdir(ctx context.Context, c *Client, p string) error {
	return c.logosMkdir(ctx, p)
}

func (a *logosAdapter) Rename(ctx context.Context, c *Client, oldPath, newPath string) error {
	return c.logosRename(ctx, oldPath, newPath)
}

// ---------- cmd_get / cmd_post adapter (plain command shells) ----------

type cmdAdapter struct {
	id     string
	method string
}

func (a *cmdAdapter) ID() string             { return a.id }
func (a *cmdAdapter) Label() string          { return a.method + " 命令执行壳" }
func (a *cmdAdapter) Capabilities() []string { return []string{"exec"} }
func (a *cmdAdapter) RequiresPassword() bool { return false }
func (a *cmdAdapter) DefaultParam() string   { return "cmd" }

func (a *cmdAdapter) Test(ctx context.Context, c *Client) (string, error) {
	nonce := probeNonce()
	res, err := c.cmdExec(ctx, a.method, "echo "+nonce)
	if err != nil {
		return "", err
	}
	if !strings.Contains(res.Stdout, nonce) {
		return "", errors.New("payload: 探针未回显 nonce（响应的不是命令执行壳，或参数名称不匹配）")
	}
	return a.method + " " + c.sess.Param + " ok", nil
}

func (a *cmdAdapter) Exec(ctx context.Context, c *Client, command string) (model.ExecResult, error) {
	return c.cmdExec(ctx, a.method, command)
}

func (a *cmdAdapter) List(ctx context.Context, c *Client, dir string) ([]model.FileEntry, error) {
	if c.cmdBridgeEnabled() {
		return c.cmdBridgeList(ctx, dir)
	}
	return nil, errFilesUnsupported(a.id, "文件列表")
}

func (a *cmdAdapter) Read(ctx context.Context, c *Client, p string) ([]byte, error) {
	if c.cmdBridgeEnabled() {
		return c.cmdBridgeRead(ctx, p)
	}
	return nil, errFilesUnsupported(a.id, "读取文件")
}

func (a *cmdAdapter) Write(ctx context.Context, c *Client, p string, raw []byte) error {
	if c.cmdBridgeEnabled() {
		return c.cmdBridgeWrite(ctx, p, raw)
	}
	return errFilesUnsupported(a.id, "写入文件")
}

func (a *cmdAdapter) Delete(ctx context.Context, c *Client, p string) error {
	if c.cmdBridgeEnabled() {
		return c.cmdBridgeDelete(ctx, p)
	}
	return errFilesUnsupported(a.id, "删除文件")
}

func (a *cmdAdapter) Mkdir(ctx context.Context, c *Client, p string) error {
	if c.cmdBridgeEnabled() {
		return c.cmdBridgeMkdir(ctx, p)
	}
	return errFilesUnsupported(a.id, "新建目录")
}

func (a *cmdAdapter) Rename(ctx context.Context, c *Client, oldPath, newPath string) error {
	if c.cmdBridgeEnabled() {
		return c.cmdBridgeRename(ctx, oldPath, newPath)
	}
	return errFilesUnsupported(a.id, "重命名")
}
