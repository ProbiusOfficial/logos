package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"logos/internal/model"
)

const (
	stableFileFrameReq   = "\x00LGSFILE:"
	stableFileReadChunk  = 256 * 1024
	stableFileWriteChunk = 128 * 1024
	stableFileOpTimeout  = 20 * time.Second
	stableFileMaxBytes   = 32 << 20
)

type stableFileRequest struct {
	Op     string `json:"op"`
	Path   string `json:"path,omitempty"`
	From   string `json:"from,omitempty"`
	To     string `json:"to,omitempty"`
	Offset int64  `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	First  bool   `json:"first,omitempty"`
	Data   string `json:"data,omitempty"`
}

type stableFileResponse struct {
	OK      bool              `json:"ok"`
	Error   string            `json:"error,omitempty"`
	Entries []model.FileEntry `json:"entries,omitempty"`
	Data    string            `json:"data,omitempty"`
	Offset  int64             `json:"offset,omitempty"`
	Size    int64             `json:"size,omitempty"`
	EOF     bool              `json:"eof,omitempty"`
	Written int64             `json:"written,omitempty"`
}

func isStableSession(sess model.Session) bool {
	return sess.Kind == "reverse" || sess.Kind == "bind"
}

func stableAgentProto(sess model.Session) int {
	if sess.Extra == nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(sess.Extra["agentProto"]))
	if err != nil {
		return 0
	}
	return n
}

func stableFileSupported(sess model.Session) bool {
	return isStableSession(sess) && stableAgentProto(sess) >= 3
}

func stableFileEnabled(sess model.Session) bool {
	return stableFileSupported(sess) && sess.Extra != nil && sess.Extra["fileEnabled"] == "1"
}

func stableCapsWithFiles(caps []string, enabled bool) []string {
	out := make([]string, 0, len(caps)+1)
	hasExec, hasPTY := false, false
	for _, c := range caps {
		if c == "file" {
			continue
		}
		if c == "exec" {
			hasExec = true
		}
		if c == "pty" {
			hasPTY = true
		}
		out = append(out, c)
	}
	if !hasExec {
		out = append([]string{"exec"}, out...)
	}
	if !hasPTY {
		out = append(out, "pty")
	}
	if enabled {
		out = append(out, "file")
	}
	return out
}

// SetStableFiles toggles in-band file management for a stable reverse/bind
// shell. Agents older than agentProto 3 do not understand file frames, so
// enabling is rejected for them instead of leaking NUL frames into the PTY.
func (c *Core) SetStableFiles(sessionID string, enabled bool) (model.Session, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return model.Session{}, errors.New("sessionId is required")
	}
	c.dataMu.Lock()
	sess, err := c.getSession(sessionID)
	if err != nil {
		c.dataMu.Unlock()
		return model.Session{}, err
	}
	if !isStableSession(sess) {
		c.dataMu.Unlock()
		return model.Session{}, errors.New("仅稳定 Shell 支持文件管理开关")
	}
	if enabled && stableAgentProto(sess) < 3 {
		c.dataMu.Unlock()
		return model.Session{}, errors.New("当前稳定 Shell 代理不支持文件管理，请重新生成稳定 Shell")
	}
	if sess.Extra == nil {
		sess.Extra = map[string]string{}
	}
	if enabled {
		sess.Extra["fileEnabled"] = "1"
	} else {
		delete(sess.Extra, "fileEnabled")
	}
	sess.Capabilities = stableCapsWithFiles(sess.Capabilities, enabled)
	sess.UpdatedAt = time.Now().UnixMilli()
	if err := c.putSession(sess); err != nil {
		c.dataMu.Unlock()
		return model.Session{}, err
	}
	c.dataMu.Unlock()
	state := "关闭"
	if enabled {
		state = "开启"
	}
	c.auditEvent("human", "session.files", sess.ID, fmt.Sprintf("%s %s文件管理", sess.Name, state), true, nil)
	c.emit("session", "files", fmt.Sprintf("%s 已%s文件管理", sess.Name, state), true, map[string]any{
		"sessionId": sess.ID,
		"enabled":   enabled,
	})
	return sess, nil
}

func (c *Core) dispatchStableFileFrame(connID, id string, payload []byte) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(payload)))
	if err != nil {
		return
	}
	var resp stableFileResponse
	if json.Unmarshal(raw, &resp) != nil {
		return
	}
	c.stableFileMu.Lock()
	ch := c.stableFileWaiters[id]
	if ch != nil {
		delete(c.stableFileWaiters, id)
	}
	c.stableFileMu.Unlock()
	if ch != nil {
		select {
		case ch <- resp:
		default:
		}
	}
}

func (c *Core) stableFileCall(sess model.Session, req stableFileRequest) (stableFileResponse, error) {
	if !stableFileSupported(sess) {
		return stableFileResponse{}, errors.New("当前稳定 Shell 代理不支持文件管理，请重新生成稳定 Shell")
	}
	if !stableFileEnabled(sess) {
		return stableFileResponse{}, errors.New("稳定 Shell 文件管理未开启")
	}
	if sess.State == "offline" {
		return stableFileResponse{}, errors.New("稳定 Shell 已离线，请重新建立稳定 Shell")
	}
	connID := ""
	if sess.Extra != nil {
		connID = sess.Extra["connId"]
	}
	if connID == "" {
		return stableFileResponse{}, errors.New("稳定 Shell 没有活动连接")
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return stableFileResponse{}, err
	}
	id := "sf" + randomHex(6)
	frame := stableFileFrameReq + id + ":" + base64.StdEncoding.EncodeToString(payload) + "\n"
	wait := make(chan stableFileResponse, 1)
	c.stableFileMu.Lock()
	if c.stableFileWaiters == nil {
		c.stableFileWaiters = map[string]chan stableFileResponse{}
	}
	c.stableFileWaiters[id] = wait
	c.stableFileMu.Unlock()
	defer func() {
		c.stableFileMu.Lock()
		delete(c.stableFileWaiters, id)
		c.stableFileMu.Unlock()
	}()

	if sess.Extra["transport"] == "http" {
		hc := c.getHTTPStableConn(connID)
		if hc == nil {
			c.markSessionOffline(sess.ID, connID)
			return stableFileResponse{}, errors.New("稳定 Shell 连接已断开，请在扩展面板重新建立稳定 Shell")
		}
		if err := hc.Write(frame); err != nil {
			if isStaleConnErr(err) {
				c.markSessionOffline(sess.ID, connID)
				return stableFileResponse{}, errors.New("稳定 Shell 连接已断开，请在扩展面板重新建立稳定 Shell")
			}
			return stableFileResponse{}, err
		}
	} else {
		if err := c.tunnels.WriteConn(connID, frame); err != nil {
			if isStaleConnErr(err) {
				c.markSessionOffline(sess.ID, connID)
				return stableFileResponse{}, errors.New("稳定 Shell 连接已断开，请在扩展面板重新建立稳定 Shell")
			}
			return stableFileResponse{}, err
		}
	}
	timer := time.NewTimer(stableFileOpTimeout)
	defer timer.Stop()
	select {
	case resp := <-wait:
		return resp, nil
	case <-timer.C:
		return stableFileResponse{}, errors.New("稳定 Shell 未响应文件请求")
	}
}

func stableErrText(resp stableFileResponse, fallback string) string {
	if strings.TrimSpace(resp.Error) != "" {
		return strings.TrimSpace(resp.Error)
	}
	return fallback
}

func (c *Core) stableListFiles(sess model.Session, dir string) ([]model.FileEntry, error) {
	resp, err := c.stableFileCall(sess, stableFileRequest{Op: "list", Path: dir})
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, errors.New(stableErrText(resp, "读取目录失败"))
	}
	if resp.Entries == nil {
		resp.Entries = []model.FileEntry{}
	}
	return resp.Entries, nil
}

func (c *Core) stableReadFile(sess model.Session, p string) (model.FileContent, error) {
	var buf bytes.Buffer
	offset := int64(0)
	for {
		resp, err := c.stableFileCall(sess, stableFileRequest{
			Op:     "read",
			Path:   p,
			Offset: offset,
			Limit:  stableFileReadChunk,
		})
		if err != nil {
			return model.FileContent{}, err
		}
		if !resp.OK {
			return model.FileContent{}, errors.New(stableErrText(resp, "读取文件失败"))
		}
		if resp.Size > stableFileMaxBytes {
			return model.FileContent{}, errors.New("文件超过 32 MB 上限")
		}
		chunk, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(resp.Data))
		if derr != nil {
			return model.FileContent{}, errors.New("读取响应解码失败")
		}
		if int64(buf.Len())+int64(len(chunk)) > stableFileMaxBytes {
			return model.FileContent{}, errors.New("文件超过 32 MB 上限")
		}
		buf.Write(chunk)
		if resp.EOF || len(chunk) == 0 {
			break
		}
		next := resp.Offset
		if next <= offset {
			next = offset + int64(len(chunk))
		}
		offset = next
	}
	return buildStableFileContent(p, buf.Bytes()), nil
}

func (c *Core) stableWriteFile(sess model.Session, p string, raw []byte) error {
	sendChunk := func(offset int, chunk []byte, first bool) error {
		resp, err := c.stableFileCall(sess, stableFileRequest{
			Op:     "write",
			Path:   p,
			Offset: int64(offset),
			First:  first,
			Data:   base64.StdEncoding.EncodeToString(chunk),
		})
		if err != nil {
			return err
		}
		if !resp.OK {
			return errors.New(stableErrText(resp, "写入文件失败"))
		}
		return nil
	}
	if len(raw) == 0 {
		return sendChunk(0, nil, true)
	}
	for off := 0; off < len(raw); {
		n := stableFileWriteChunk
		if len(raw)-off < n {
			n = len(raw) - off
		}
		if err := sendChunk(off, raw[off:off+n], off == 0); err != nil {
			return err
		}
		off += n
	}
	return nil
}

func (c *Core) stableDeleteFile(sess model.Session, p string) error {
	resp, err := c.stableFileCall(sess, stableFileRequest{Op: "delete", Path: p})
	if err != nil {
		return err
	}
	if !resp.OK {
		return errors.New(stableErrText(resp, "删除失败"))
	}
	return nil
}

func (c *Core) stableMkdir(sess model.Session, p string) error {
	resp, err := c.stableFileCall(sess, stableFileRequest{Op: "mkdir", Path: p})
	if err != nil {
		return err
	}
	if !resp.OK {
		return errors.New(stableErrText(resp, "创建目录失败"))
	}
	return nil
}

func (c *Core) stableRenameFile(sess model.Session, oldPath, newPath string) error {
	resp, err := c.stableFileCall(sess, stableFileRequest{Op: "rename", From: oldPath, To: newPath})
	if err != nil {
		return err
	}
	if !resp.OK {
		return errors.New(stableErrText(resp, "重命名失败"))
	}
	return nil
}

func decodeStableBase64(content string) ([]byte, error) {
	cleaned := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		}
		return r
	}, content)
	if data, err := base64.StdEncoding.DecodeString(cleaned); err == nil {
		return data, nil
	}
	if data, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(cleaned, "=")); err == nil {
		return data, nil
	}
	return nil, errors.New("写入内容不是合法的 base64")
}

func buildStableFileContent(p string, raw []byte) model.FileContent {
	sum := sha256.Sum256(raw)
	fc := model.FileContent{
		Path:   p,
		Name:   stablePathBase(p),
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

func stablePathBase(p string) string {
	norm := strings.ReplaceAll(p, `\`, "/")
	base := path.Base(norm)
	if base == "." || base == "/" || base == "" {
		return p
	}
	return base
}
