package payload

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"logos/internal/model"
)

// The command-channel file bridge implements file operations on plain command
// shells (cmd_get / cmd_post) by running POSIX shell or PowerShell commands
// through the existing command parameter. It is opt-in via
// Session.Extra["cmdBridge"]="1" and clearly weaker than a native payload
// protocol (one or more commands per file operation, no real exit codes).

func (c *Client) cmdBridgeEnabled() bool {
	if c.sess.Payload != "cmd_get" && c.sess.Payload != "cmd_post" {
		return false
	}
	return c.sess.Extra != nil && c.sess.Extra["cmdBridge"] == "1"
}

func (c *Client) cmdBridgeMethod() string {
	if c.sess.Payload == "cmd_post" {
		return http.MethodPost
	}
	return http.MethodGet
}

func (c *Client) cmdBridgeRun(ctx context.Context, command string) (string, error) {
	res, err := c.cmdExec(ctx, c.cmdBridgeMethod(), command)
	if err != nil {
		return "", err
	}
	return res.Stdout, nil
}

func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func psQuote(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

func extractMarked(out, begin, end string) (string, error) {
	i := strings.Index(out, begin)
	if i < 0 {
		return "", fmt.Errorf("响应缺少开始标记: %s", bodySnippet([]byte(out)))
	}
	rest := out[i+len(begin):]
	j := strings.Index(rest, end)
	if j < 0 {
		return "", fmt.Errorf("响应缺少结束标记: %s", bodySnippet([]byte(out)))
	}
	return rest[:j], nil
}

func (c *Client) detectBridgeOS(ctx context.Context) (string, error) {
	if c.bridgeOSName != "" {
		return c.bridgeOSName, nil
	}
	out, err := c.cmdBridgeRun(ctx, "uname -s 2>/dev/null || echo Windows")
	if err != nil {
		return "", err
	}
	low := strings.ToLower(out)
	switch {
	case strings.Contains(low, "linux"), strings.Contains(low, "darwin"), strings.Contains(low, "bsd"):
		c.bridgeOSName = "linux"
	case strings.Contains(low, "windows"), strings.Contains(low, "mingw"), strings.Contains(low, "msys"):
		c.bridgeOSName = "windows"
	default:
		return "", fmt.Errorf("无法识别目标系统（uname 输出: %s）", bodySnippet([]byte(out)))
	}
	return c.bridgeOSName, nil
}

func (c *Client) cmdBridgeList(ctx context.Context, dir string) ([]model.FileEntry, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		dir = "."
	}
	osName, err := c.detectBridgeOS(ctx)
	if err != nil {
		return nil, err
	}
	tag := probeNonce()
	begin, end, errMark := tag+"_B", tag+"_E", tag+"_ERR"
	var cmd string
	if osName == "windows" {
		d := psQuote(dir)
		cmd = `powershell -NoP -Command "$d='` + d + `'; ` +
			`if(-not (Test-Path -LiteralPath $d)){Write-Output '` + errMark + `'; exit 0}; ` +
			`Write-Output '` + begin + `'; ` +
			`Get-ChildItem -LiteralPath $d -Force | ForEach-Object { ` +
			`$t=if($_.PSIsContainer){'dir'}elseif($_.Attributes -band [IO.FileAttributes]::ReparsePoint){'link'}else{'file'}; ` +
			`$s=if($_.PSIsContainer){0}else{$_.Length}; ` +
			`Write-Output ($t+[char]9+$s+[char]9+''+[char]9+$_.LastWriteTime.ToString('yyyy-MM-dd HH:mm')+[char]9+$_.Name); }; ` +
			`Write-Output '` + end + `'"`
	} else {
		cmd = "if ! cd -- " + shQuote(dir) + " 2>/dev/null; then echo " + errMark + "; exit 0; fi\n" +
			"echo " + begin + "\n" +
			`for f in * .[!.]* ..?*; do ` +
			`[ -e "$f" ] || [ -L "$f" ] || continue; ` +
			`if [ -L "$f" ]; then t=link; elif [ -d "$f" ]; then t=dir; else t=file; fi; ` +
			`s=$(stat -c %s -- "$f" 2>/dev/null); [ -n "$s" ] || s=0; ` +
			`p=$(stat -c %a -- "$f" 2>/dev/null); ` +
			`mt=$(stat -c %Y -- "$f" 2>/dev/null); ` +
			`printf '%s\t%s\t%s\t%s\t%s\n' "$t" "$s" "$p" "$mt" "$f"; done` + "\n" +
			"echo " + end
	}
	out, err := c.cmdBridgeRun(ctx, cmd)
	if err != nil {
		return nil, err
	}
	if strings.Contains(out, errMark) {
		return nil, fmt.Errorf("目录不存在或无法读取: %s", dir)
	}
	body, err := extractMarked(out, begin, end)
	if err != nil {
		return nil, err
	}
	entries := make([]model.FileEntry, 0)
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 5)
		if len(parts) < 5 {
			continue
		}
		size, _ := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
		name := parts[4]
		full := name
		if osName == "windows" {
			full = strings.TrimRight(dir, `\/`) + `\` + name
		} else {
			full = strings.TrimRight(dir, "/") + "/" + name
			if full == "/"+name && dir == "/" {
				full = "/" + name
			}
		}
		mt := strings.TrimSpace(parts[3])
		if n, perr := strconv.ParseInt(mt, 10, 64); perr == nil && n > 0 {
			mt = time.Unix(n, 0).Format("2006-01-02 15:04")
		}
		entries = append(entries, model.FileEntry{
			Name:    name,
			Path:    full,
			Type:    parts[0],
			Size:    size,
			Perm:    parts[2],
			ModTime: mt,
		})
	}
	return entries, nil
}

func (c *Client) cmdBridgeRead(ctx context.Context, p string) ([]byte, error) {
	osName, err := c.detectBridgeOS(ctx)
	if err != nil {
		return nil, err
	}
	tag := probeNonce()
	begin, end, errMark := tag+"_B", tag+"_E", tag+"_ERR"
	var cmd string
	if osName == "windows" {
		cmd = `powershell -NoP -Command "$p='` + psQuote(p) + `'; ` +
			`if(-not (Test-Path -LiteralPath $p -PathType Leaf)){Write-Output '` + errMark + `'; exit 0}; ` +
			`Write-Output '` + begin + `'; Write-Output ([Convert]::ToBase64String([IO.File]::ReadAllBytes($p))); Write-Output '` + end + `'"`
	} else {
		q := shQuote(p)
		cmd = "if [ ! -f " + q + " ]; then echo " + errMark + "; exit 0; fi\n" +
			"echo " + begin + "\nbase64 < " + q + " 2>/dev/null\necho " + end
	}
	out, err := c.cmdBridgeRun(ctx, cmd)
	if err != nil {
		return nil, err
	}
	if strings.Contains(out, errMark) {
		return nil, fmt.Errorf("文件不存在: %s", p)
	}
	body, err := extractMarked(out, begin, end)
	if err != nil {
		return nil, err
	}
	raw, err := decodeBase64Flexible(body)
	if err != nil {
		return nil, fmt.Errorf("读取 %s 的响应 base64 解码失败: %w", p, err)
	}
	return raw, nil
}

const bridgeChunkSize = 600

func splitChunks(s string, size int) []string {
	if s == "" {
		return nil
	}
	out := make([]string, 0, (len(s)+size-1)/size)
	for len(s) > 0 {
		n := size
		if len(s) < n {
			n = len(s)
		}
		out = append(out, s[:n])
		s = s[n:]
	}
	return out
}

func (c *Client) cmdBridgeWrite(ctx context.Context, p string, raw []byte) error {
	osName, err := c.detectBridgeOS(ctx)
	if err != nil {
		return err
	}
	b64 := base64.StdEncoding.EncodeToString(raw)
	chunks := splitChunks(b64, bridgeChunkSize)
	q := shQuote(p)
	if osName == "windows" {
		tmp := p + ".lgsb64"
		parent := ""
		if i := strings.LastIndexAny(p, `\/`); i > 0 {
			parent = p[:i]
		} else if i == 0 {
			parent = p[:1]
		}
		if parent != "" {
			if _, err := c.cmdBridgeRun(ctx, `powershell -NoP -Command "New-Item -ItemType Directory -Force -Path '`+psQuote(parent)+`' | Out-Null"`); err != nil {
				return err
			}
		}
		first := true
		for _, ch := range chunks {
			var cmd string
			if first {
				cmd = `powershell -NoP -Command "[IO.File]::WriteAllText('` + psQuote(tmp) + `','` + ch + `')"`
				first = false
			} else {
				cmd = `powershell -NoP -Command "[IO.File]::AppendAllText('` + psQuote(tmp) + `','` + ch + `')"`
			}
			if _, err := c.cmdBridgeRun(ctx, cmd); err != nil {
				return err
			}
		}
		if len(chunks) == 0 {
			if _, err := c.cmdBridgeRun(ctx, `powershell -NoP -Command "[IO.File]::WriteAllText('`+psQuote(tmp)+`','')"`); err != nil {
				return err
			}
		}
		decodeCmd := `powershell -NoP -Command "[IO.File]::WriteAllBytes('` + psQuote(p) + `',[Convert]::FromBase64String([IO.File]::ReadAllText('` + psQuote(tmp) + `'))); Remove-Item -LiteralPath '` + psQuote(tmp) + `' -Force; (Get-Item -LiteralPath '` + psQuote(p) + `').Length"`
		out, err := c.cmdBridgeRun(ctx, decodeCmd)
		if err != nil {
			return err
		}
		n, _ := strconv.ParseInt(strings.TrimSpace(firstNonEmptyLine(out)), 10, 64)
		if n != int64(len(raw)) {
			return fmt.Errorf("写入校验失败: 期望 %d bytes，目标回读 %q", len(raw), bodySnippet([]byte(out)))
		}
		return nil
	}
	// POSIX: ensure base64 exists, create parent directory, then stream chunks.
	if out, err := c.cmdBridgeRun(ctx, "command -v base64 >/dev/null 2>&1 && echo OK || echo NO"); err != nil {
		return err
	} else if !strings.Contains(out, "OK") {
		return errors.New("目标缺少 base64 命令，无法启用命令通道文件写入")
	}
	if _, err := c.cmdBridgeRun(ctx, "mkdir -p -- \"$(dirname "+q+")\" 2>/dev/null; true"); err != nil {
		return err
	}
	if len(chunks) == 0 {
		if _, err := c.cmdBridgeRun(ctx, ": > "+q); err != nil {
			return err
		}
	} else {
		for i, ch := range chunks {
			redir := ">"
			if i > 0 {
				redir = ">>"
			}
			cmd := "printf '%s' '" + ch + "' | base64 -d " + redir + " " + q
			if _, err := c.cmdBridgeRun(ctx, cmd); err != nil {
				return err
			}
		}
	}
	out, err := c.cmdBridgeRun(ctx, "wc -c < "+q)
	if err != nil {
		return err
	}
	n, _ := strconv.ParseInt(strings.TrimSpace(firstNonEmptyLine(out)), 10, 64)
	if n != int64(len(raw)) {
		_, _ = c.cmdBridgeRun(ctx, "rm -f -- "+q)
		return fmt.Errorf("写入校验失败: 期望 %d bytes，目标回读 %q", len(raw), bodySnippet([]byte(out)))
	}
	return nil
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(strings.TrimRight(line, "\r"))
		if line != "" {
			return line
		}
	}
	return ""
}

func (c *Client) cmdBridgeDelete(ctx context.Context, p string) error {
	osName, err := c.detectBridgeOS(ctx)
	if err != nil {
		return err
	}
	if osName == "windows" {
		cmd := `powershell -NoP -Command "Remove-Item -LiteralPath '` + psQuote(p) + `' -Recurse -Force -ErrorAction SilentlyContinue; if(Test-Path -LiteralPath '` + psQuote(p) + `'){'EXISTS'}else{'GONE'}"`
		out, err := c.cmdBridgeRun(ctx, cmd)
		if err != nil {
			return err
		}
		if !strings.Contains(out, "GONE") {
			return fmt.Errorf("删除失败: %s", p)
		}
		return nil
	}
	q := shQuote(p)
	out, err := c.cmdBridgeRun(ctx, "rm -rf -- "+q+"; if [ -e "+q+" ] || [ -L "+q+" ]; then echo EXISTS; else echo GONE; fi")
	if err != nil {
		return err
	}
	if !strings.Contains(out, "GONE") {
		return fmt.Errorf("删除失败: %s", p)
	}
	return nil
}

func (c *Client) cmdBridgeMkdir(ctx context.Context, p string) error {
	osName, err := c.detectBridgeOS(ctx)
	if err != nil {
		return err
	}
	if osName == "windows" {
		cmd := `powershell -NoP -Command "New-Item -ItemType Directory -Force -Path '` + psQuote(p) + `' | Out-Null; if(Test-Path -LiteralPath '` + psQuote(p) + `' -PathType Container){'OK'}else{'FAIL'}"`
		out, err := c.cmdBridgeRun(ctx, cmd)
		if err != nil {
			return err
		}
		if !strings.Contains(out, "OK") {
			return fmt.Errorf("创建目录失败: %s", p)
		}
		return nil
	}
	q := shQuote(p)
	out, err := c.cmdBridgeRun(ctx, "mkdir -p -- "+q+" 2>/dev/null; if [ -d "+q+" ]; then echo OK; else echo FAIL; fi")
	if err != nil {
		return err
	}
	if !strings.Contains(out, "OK") {
		return fmt.Errorf("创建目录失败: %s", p)
	}
	return nil
}

func (c *Client) cmdBridgeRename(ctx context.Context, oldPath, newPath string) error {
	osName, err := c.detectBridgeOS(ctx)
	if err != nil {
		return err
	}
	if osName == "windows" {
		parent := ""
		if i := strings.LastIndexAny(newPath, `\/`); i > 0 {
			parent = newPath[:i]
		} else if i == 0 {
			parent = newPath[:1]
		}
		mkdirPart := ""
		if parent != "" {
			mkdirPart = `New-Item -ItemType Directory -Force -Path '` + psQuote(parent) + `' | Out-Null; `
		}
		cmd := `powershell -NoP -Command "` + mkdirPart +
			`Move-Item -LiteralPath '` + psQuote(oldPath) + `' -Destination '` + psQuote(newPath) + `' -Force -ErrorAction SilentlyContinue; ` +
			`if(Test-Path -LiteralPath '` + psQuote(newPath) + `'){'OK'}else{'FAIL'}"`
		out, err := c.cmdBridgeRun(ctx, cmd)
		if err != nil {
			return err
		}
		if !strings.Contains(out, "OK") {
			return fmt.Errorf("重命名失败: %s → %s", oldPath, newPath)
		}
		return nil
	}
	oq, nq := shQuote(oldPath), shQuote(newPath)
	cmd := "mkdir -p -- \"$(dirname " + nq + ")\" 2>/dev/null; mv -- " + oq + " " + nq + " 2>/dev/null; if [ -e " + nq + " ] || [ -L " + nq + " ]; then echo OK; else echo FAIL; fi"
	out, err := c.cmdBridgeRun(ctx, cmd)
	if err != nil {
		return err
	}
	if !strings.Contains(out, "OK") {
		return fmt.Errorf("重命名失败: %s → %s", oldPath, newPath)
	}
	return nil
}
