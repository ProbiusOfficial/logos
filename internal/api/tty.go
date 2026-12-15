package api

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"logos/internal/model"
)

const ttyProbeCommand = "printf 'TTY='; (tty 2>&1 || true); printf '\\nTERM=%s\\n' \"${TERM:-}\"; printf 'SIZE='; (stty size 2>&1 || true); printf '\\nTOOLS='; for x in python3 python script socat base64; do command -v \"$x\" >/dev/null 2>&1 && printf '%s ' \"$x\"; done; echo"

func (c *Core) runSessionCommand(sess model.Session, command string, timeout time.Duration) (string, error) {
	cl, ctx, cancel, err := c.newPayloadClient(sess, timeout)
	if err != nil {
		return "", err
	}
	defer cancel()
	res, err := cl.Exec(ctx, command)
	if err != nil {
		return "", err
	}
	return res.Stdout, nil
}

// DetectTTY probes whether commands run inside a pseudo terminal and which
// TTY-upgrade tools are available on the target. It is read-only and does not
// change session state.
func (c *Core) DetectTTY(sessionID string) (model.TTYDetectResult, error) {
	sess, err := c.getSession(strings.TrimSpace(sessionID))
	if err != nil {
		return model.TTYDetectResult{}, err
	}
	if sess.Kind != "webshell" {
		return model.TTYDetectResult{OK: true, State: "tty", Platform: "shell", Message: "反向 Shell 自带交互 TTY"}, nil
	}
	osOut, err := c.runSessionCommand(sess, "uname -s 2>/dev/null || echo Windows", 20*time.Second)
	if err != nil {
		return model.TTYDetectResult{}, err
	}
	low := strings.ToLower(osOut)
	if strings.Contains(low, "windows") || strings.Contains(low, "mingw") || strings.Contains(low, "msys") {
		return model.TTYDetectResult{
			OK: true, State: "pseudo", Platform: "Windows",
			Message: "Windows 目标暂未提供 TTY 固化技法（预留后续 PowerShell / ConPTY 方案）",
		}, nil
	}
	platform := "Linux"
	if strings.Contains(low, "darwin") {
		platform = "macOS"
	}
	out, err := c.runSessionCommand(sess, ttyProbeCommand, 20*time.Second)
	if err != nil {
		return model.TTYDetectResult{}, err
	}
	res := model.TTYDetectResult{OK: true, Platform: platform, State: "pseudo"}
	lines := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "TTY=") {
			v := strings.TrimSpace(strings.TrimPrefix(line, "TTY="))
			if v != "" && !strings.Contains(strings.ToLower(v), "not a tty") && !strings.Contains(v, "错误") && !strings.Contains(v, "not found") {
				res.State = "semi"
			}
		}
		if strings.HasPrefix(line, "TERM=") {
			res.Term = strings.TrimSpace(strings.TrimPrefix(line, "TERM="))
			if res.Term != "" && res.Term != "dumb" && res.State == "semi" {
				res.State = "tty"
			}
		}
		if strings.HasPrefix(line, "SIZE=") {
			v := strings.TrimSpace(strings.TrimPrefix(line, "SIZE="))
			if v != "" && !strings.Contains(v, "Inappropriate") && !strings.Contains(v, "not a tty") {
				res.Size = v
			}
		}
		if strings.HasPrefix(line, "TOOLS=") {
			res.Tools = strings.Fields(strings.TrimPrefix(line, "TOOLS="))
		}
	}
	for _, t := range res.Tools {
		if t == "script" {
			res.CanFix = true
			res.Recommended = "script"
			break
		}
	}
	if res.State == "pseudo" {
		if res.CanFix {
			res.Message = "伪终端（无 TTY）：目标具备 script，可启用命令包装器获得伪终端执行环境"
		} else {
			res.Message = "伪终端（无 TTY）：目标未检测到 script，暂无可固化技法"
		}
	} else {
		res.Message = "当前命令已具备 TTY 环境"
	}
	return res, nil
}

// ApplyTTYFix enables the script command wrapper for a session when the tool
// is available and a verification command succeeds. Subsequent Exec calls run
// through `script -qc <command> /dev/null`, giving each command a PTY.
func (c *Core) ApplyTTYFix(sessionID, technique string) (model.TTYFixResult, error) {
	sess, err := c.getSession(strings.TrimSpace(sessionID))
	if err != nil {
		return model.TTYFixResult{}, err
	}
	if sess.Kind != "webshell" {
		return model.TTYFixResult{}, errors.New("仅 webshell 会话支持 TTY 固化")
	}
	technique = strings.TrimSpace(technique)
	if technique == "" {
		technique = "script"
	}
	if technique != "script" {
		return model.TTYFixResult{OK: false, Technique: technique, Message: "暂不支持的固化技法: " + technique}, nil
	}
	chk, err := c.runSessionCommand(sess, "command -v script >/dev/null 2>&1 && echo OK || echo NO", 20*time.Second)
	if err != nil {
		return model.TTYFixResult{}, err
	}
	if !strings.Contains(chk, "OK") {
		return model.TTYFixResult{OK: false, State: "pseudo", Technique: technique, Message: "目标缺少 script 命令，无法启用 TTY 包装器"}, nil
	}
	nonce := "LGS_TTY_" + randomHex(3)
	testOut, err := c.runSessionCommand(sess, "script -qc 'echo "+nonce+"' /dev/null", 25*time.Second)
	if err != nil {
		return model.TTYFixResult{}, err
	}
	if !strings.Contains(testOut, nonce) {
		return model.TTYFixResult{OK: false, State: "pseudo", Technique: technique, Message: "script 包装验证失败: " + truncateRunes(strings.TrimSpace(testOut), 120)}, nil
	}
	c.dataMu.Lock()
	cur, gerr := c.getSession(sess.ID)
	if gerr != nil {
		c.dataMu.Unlock()
		return model.TTYFixResult{}, gerr
	}
	if cur.Extra == nil {
		cur.Extra = map[string]string{}
	}
	cur.Extra["ttyWrapper"] = "script"
	cur.Extra["ttyState"] = "fixed"
	cur.Extra["ttyTechnique"] = "script"
	cur.UpdatedAt = time.Now().UnixMilli()
	perr := c.putSession(cur)
	c.dataMu.Unlock()
	if perr != nil {
		return model.TTYFixResult{}, perr
	}
	c.auditEvent("human", "session.tty", cur.ID, fmt.Sprintf("%s 启用 TTY 命令包装（script）", cur.Name), true, nil)
	c.emit("session", "tty", fmt.Sprintf("%s 已固化 TTY（script 包装）", cur.Name), true, map[string]any{
		"sessionId": cur.ID,
		"state":     "fixed",
	})
	return model.TTYFixResult{
		OK: true, State: "fixed", Technique: "script",
		Detail:  "已启用 script 命令包装器（后续每条命令经伪终端执行）",
		Message: "TTY 已固化",
	}, nil
}
