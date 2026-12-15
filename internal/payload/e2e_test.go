package payload

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"logos/internal/generator"
	"logos/internal/model"
)

const e2eLogosPassword = "Logos_2026_9f2c"
const e2eQuotePassword = `Logos'Quote\2026`

// startPHPServer generates all shells into a fresh temp dir and starts the PHP
// built-in server on a free localhost port. If PHP is unavailable, or the
// temp .php files disappear / the server refuses to start (e.g. antivirus
// interference), the test is skipped rather than failed.
func startPHPServer(t *testing.T) (dir, baseURL string) {
	t.Helper()
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("未找到 php 可执行文件，跳过 PHP 真实端到端测试")
	}
	if out, err := exec.Command(php, "-v").CombinedOutput(); err != nil {
		t.Skipf("php 不可用（%v）: %s，跳过 PHP 真实端到端测试", err, string(out))
	}

	dir = t.TempDir()
	specs := []struct {
		filename string
		req      model.GenRequest
	}{
		{"shell.php", model.GenRequest{Lang: "php", Kind: "mini", Param: "lgs", Encode: "raw"}},
		{"shell_b64.php", model.GenRequest{Lang: "php", Kind: "mini", Param: "lgs", Encode: "base64"}},
		{"shell_obf.php", model.GenRequest{Lang: "php", Kind: "mini", Param: "lgs", Encode: "obf"}},
		{"shell_obf_min.php", model.GenRequest{Lang: "php", Kind: "mini", Param: "lgs", Encode: "obf", Comments: true, Minify: true}},
		{"logos.php", model.GenRequest{Lang: "php", Kind: "logos", Password: e2eLogosPassword}},
		{"logos_min.php", model.GenRequest{Lang: "php", Kind: "logos", Password: e2eLogosPassword, Comments: true, Minify: true}},
		{"logos_quote.php", model.GenRequest{Lang: "php", Kind: "logos", Password: e2eQuotePassword}},
	}
	for _, sp := range specs {
		res, err := generator.Generate(sp.req)
		if err != nil {
			t.Fatalf("生成 %s 失败: %v", sp.filename, err)
		}
		path := filepath.Join(dir, sp.filename)
		if err := os.WriteFile(path, []byte(res.Code), 0o644); err != nil {
			t.Skipf("写入临时 PHP 文件 %s 失败（可能被安全软件拦截）: %v", sp.filename, err)
		}
	}
	for _, sp := range specs {
		if _, err := os.Stat(filepath.Join(dir, sp.filename)); err != nil {
			t.Skipf("临时 PHP 文件 %s 不存在（可能被杀毒软件删除），跳过 PHP 真实端到端测试", sp.filename)
		}
	}

	// Pick a free port, then hand it to php -S.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("分配空闲端口失败: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	var logBuf bytes.Buffer
	cmd := exec.Command(php, "-S", addr, "-t", dir)
	cmd.Dir = dir
	cmd.Stdout = &logBuf
	cmd.Stderr = &logBuf
	if err := cmd.Start(); err != nil {
		t.Skipf("无法启动 php -S: %v", err)
	}
	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			_ = cmd.Wait()
		})
	}
	t.Cleanup(stop)

	deadline := time.Now().Add(6 * time.Second)
	for {
		conn, derr := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if derr == nil {
			_ = conn.Close()
			break
		}
		if time.Now().After(deadline) {
			stop()
			for _, sp := range specs {
				if _, err := os.Stat(filepath.Join(dir, sp.filename)); err != nil {
					t.Skipf("php -S 未能启动，且临时 PHP 文件 %s 已消失（可能被杀毒软件删除）: %s", sp.filename, logBuf.String())
				}
			}
			t.Skipf("php -S 未能在 %s 启动: %v；输出: %s", addr, derr, logBuf.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	return dir, "http://" + addr + "/"
}

// TestE2EPHP exercises the real generated shells through payload.Client against
// a locally running PHP 7.3 built-in server.
func TestE2EPHP(t *testing.T) {
	dir, baseURL := startPHPServer(t)

	variants := []struct {
		name     string
		file     string
		payload  string
		password string
	}{
		{"mini_raw", "shell.php", "mini_raw", ""},
		{"mini_base64", "shell_b64.php", "mini_base64", ""},
		{"mini_obf", "shell_obf.php", "mini_obf", ""},
		{"mini_obf_minified", "shell_obf_min.php", "mini_obf", ""},
		{"logos", "logos.php", "logos", e2eLogosPassword},
		{"logos_minified", "logos_min.php", "logos", e2eLogosPassword},
	}
	for _, v := range variants {
		v := v
		t.Run(v.name, func(t *testing.T) {
			sess := model.Session{
				ID:       "s-e2e-" + v.name,
				Name:     v.name,
				Lang:     "php",
				Kind:     "webshell",
				Payload:  v.payload,
				Param:    "lgs",
				Password: v.password,
				URL:      baseURL + v.file,
			}
			c, err := NewClient(sess, Options{Timeout: 20 * time.Second})
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}
			exerciseClient(t, c, filepath.Join(dir, "work-"+v.name))
		})
	}

	t.Run("logos_quote_password", func(t *testing.T) {
		sess := model.Session{
			ID:       "s-e2e-logos-quote",
			Name:     "logos_quote",
			Lang:     "php",
			Kind:     "webshell",
			Payload:  "logos",
			Password: e2eQuotePassword,
			URL:      baseURL + "logos_quote.php",
		}
		c, err := NewClient(sess, Options{Timeout: 20 * time.Second})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}
		ctx := context.Background()
		tr, err := c.Test(ctx)
		if err != nil || !tr.OK {
			t.Fatalf("Test (密码含引号与反斜杠) 失败: %+v, err=%v", tr, err)
		}
		er, err := c.Exec(ctx, "echo logos-quote-ok")
		if err != nil {
			t.Fatalf("Exec: %v", err)
		}
		if !strings.Contains(er.Stdout, "logos-quote-ok") {
			t.Fatalf("stdout = %q, want logos-quote-ok", er.Stdout)
		}
	})
}

func exerciseClient(t *testing.T, c *Client, workDir string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatalf("创建测试工作目录失败: %v", err)
	}
	helloPath := filepath.Join(workDir, "hello.txt")
	helloData := []byte("hello logos\n")
	if err := os.WriteFile(helloPath, helloData, 0o644); err != nil {
		t.Fatalf("写 hello.txt 失败: %v", err)
	}
	subDir := filepath.Join(workDir, "subdir")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("创建 subdir 失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "inner.txt"), []byte("inner"), 0o644); err != nil {
		t.Fatalf("写 inner.txt 失败: %v", err)
	}

	// 1. Test
	tr, err := c.Test(ctx)
	if err != nil {
		t.Fatalf("Test 返回 error: %v", err)
	}
	if !tr.OK {
		t.Fatalf("Test OK=false: %+v", tr)
	}
	if !strings.Contains(tr.Message, "php") {
		t.Errorf("Test Message = %q, 期望包含 php", tr.Message)
	}
	if len(tr.Capabilities) != 2 || tr.Capabilities[0] != "exec" || tr.Capabilities[1] != "file" {
		t.Errorf("Capabilities = %v, want [exec file]", tr.Capabilities)
	}
	if tr.LatencyMs < 0 {
		t.Errorf("LatencyMs = %d", tr.LatencyMs)
	}

	// 2. Exec: stdout, exit code 0
	er, err := c.Exec(ctx, "echo logos-e2e")
	if err != nil {
		t.Fatalf("Exec echo: %v", err)
	}
	if !strings.Contains(er.Stdout, "logos-e2e") {
		t.Errorf("stdout = %q, 期望包含 logos-e2e", er.Stdout)
	}
	if er.Command != "echo logos-e2e" {
		t.Errorf("Command = %q, 期望原样回填", er.Command)
	}
	if er.ExitCode != 0 {
		t.Errorf("ExitCode = %d, want 0", er.ExitCode)
	}
	if er.DurationMs < 0 {
		t.Errorf("DurationMs = %d", er.DurationMs)
	}

	// 3. Exec: stderr captured separately
	stderrCmd := "echo oops 1>&2"
	if runtime.GOOS != "windows" {
		stderrCmd = "echo oops >&2"
	}
	er, err = c.Exec(ctx, stderrCmd)
	if err != nil {
		t.Fatalf("Exec stderr: %v", err)
	}
	if !strings.Contains(er.Stderr, "oops") {
		t.Errorf("stderr = %q, 期望包含 oops（stdout=%q）", er.Stderr, er.Stdout)
	}

	// 4. Exec: non-zero exit code
	exitCmd := "exit /b 7"
	if runtime.GOOS != "windows" {
		exitCmd = "exit 7"
	}
	er, err = c.Exec(ctx, exitCmd)
	if err != nil {
		t.Fatalf("Exec exit code: %v", err)
	}
	if er.ExitCode != 7 {
		t.Errorf("ExitCode = %d, want 7", er.ExitCode)
	}

	// 5. List: directory entries with metadata
	entries, err := c.List(ctx, workDir)
	if err != nil {
		t.Fatalf("List(%s): %v", workDir, err)
	}
	byName := make(map[string]model.FileEntry, len(entries))
	for _, e := range entries {
		if e.Name == "." || e.Name == ".." {
			t.Errorf("List 返回了 . 或 .. 条目: %+v", e)
		}
		byName[e.Name] = e
	}
	h, ok := byName["hello.txt"]
	if !ok {
		t.Fatalf("List 缺少 hello.txt，实际条目: %+v", entries)
	}
	if h.Type != "file" {
		t.Errorf("hello.txt Type = %q, want file", h.Type)
	}
	if h.Size != int64(len(helloData)) {
		t.Errorf("hello.txt Size = %d, want %d", h.Size, len(helloData))
	}
	if h.Path == "" {
		t.Errorf("hello.txt Path 为空")
	}
	if h.Perm == "" {
		t.Errorf("hello.txt Perm 为空")
	}
	modRe := regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$`)
	if !modRe.MatchString(h.ModTime) {
		t.Errorf("hello.txt ModTime = %q, 不符合 Y-m-d H:i 格式", h.ModTime)
	}
	sd, ok := byName["subdir"]
	if !ok {
		t.Fatalf("List 缺少 subdir，实际条目: %+v", entries)
	}
	if sd.Type != "dir" || sd.Size != 0 {
		t.Errorf("subdir entry = %+v, want type=dir size=0", sd)
	}

	// List with empty path uses the PHP process cwd (server docroot).
	cwdEntries, err := c.List(ctx, "")
	if err != nil {
		t.Fatalf("List(\"\"): %v", err)
	}
	foundShell := false
	for _, e := range cwdEntries {
		if strings.HasSuffix(e.Name, ".php") {
			foundShell = true
			break
		}
	}
	if !foundShell {
		t.Errorf("List(\"\") 未列出 docroot 中的 PHP 文件: %+v", cwdEntries)
	}

	// 6. Write(text) + Read(text UTF-8)
	textPath := filepath.Join(workDir, "note.txt")
	textContent := "hello 世界\n第二行\n"
	if err := c.Write(ctx, textPath, textContent, false); err != nil {
		t.Fatalf("Write text: %v", err)
	}
	if disk, err := os.ReadFile(textPath); err != nil || string(disk) != textContent {
		t.Fatalf("写入后磁盘内容不一致: %q err=%v", disk, err)
	}
	fc, err := c.Read(ctx, textPath)
	if err != nil {
		t.Fatalf("Read text: %v", err)
	}
	if fc.Base64 {
		t.Errorf("文本文件 Base64=true，期望 false（content=%q）", fc.Content)
	}
	if fc.Content != textContent {
		t.Errorf("Read text Content = %q, want %q", fc.Content, textContent)
	}
	if fc.Size != int64(len([]byte(textContent))) {
		t.Errorf("Read text Size = %d, want %d", fc.Size, len([]byte(textContent)))
	}
	textSum := sha256.Sum256([]byte(textContent))
	if fc.SHA256 != hex.EncodeToString(textSum[:]) {
		t.Errorf("Read text SHA256 = %s, want %s", fc.SHA256, hex.EncodeToString(textSum[:]))
	}
	if fc.Path != textPath || fc.Name != "note.txt" {
		t.Errorf("Read text Path/Name = %q/%q", fc.Path, fc.Name)
	}

	// 7. Write(base64, binary) + Read(binary -> Base64=true)
	bin := []byte{0x00, 0x01, 0x02, 0xff, 0xfe, 0x10, 'A', 0x00, 0x7f}
	binPath := filepath.Join(workDir, "data.bin")
	if err := c.Write(ctx, binPath, base64.StdEncoding.EncodeToString(bin), true); err != nil {
		t.Fatalf("Write binary: %v", err)
	}
	if disk, err := os.ReadFile(binPath); err != nil || !bytes.Equal(disk, bin) {
		t.Fatalf("写入的二进制内容不一致: %v %x", err, disk)
	}
	fcBin, err := c.Read(ctx, binPath)
	if err != nil {
		t.Fatalf("Read binary: %v", err)
	}
	if !fcBin.Base64 {
		t.Errorf("二进制文件 Base64=false，期望 true")
	}
	decoded, err := base64.StdEncoding.DecodeString(fcBin.Content)
	if err != nil || !bytes.Equal(decoded, bin) {
		t.Errorf("二进制 base64 解码不一致: %x err=%v", decoded, err)
	}
	binSum := sha256.Sum256(bin)
	if fcBin.Size != int64(len(bin)) || fcBin.SHA256 != hex.EncodeToString(binSum[:]) {
		t.Errorf("二进制 Size/SHA256 = %d/%s", fcBin.Size, fcBin.SHA256)
	}

	// 8. Write auto-creates parent directories
	nestedPath := filepath.Join(workDir, "auto", "deep", "nested.txt")
	if err := c.Write(ctx, nestedPath, "nested-content", false); err != nil {
		t.Fatalf("Write nested: %v", err)
	}
	fcNested, err := c.Read(ctx, nestedPath)
	if err != nil || fcNested.Base64 || fcNested.Content != "nested-content" {
		t.Fatalf("Read nested = %+v err=%v", fcNested, err)
	}

	// 9. Mkdir (recursive + idempotent)
	mkdirPath := filepath.Join(workDir, "made", "child")
	if err := c.Mkdir(ctx, mkdirPath); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if st, err := os.Stat(mkdirPath); err != nil || !st.IsDir() {
		t.Fatalf("Mkdir 后目录不存在: %v", err)
	}
	if err := c.Mkdir(ctx, mkdirPath); err != nil {
		t.Errorf("Mkdir 已存在目录应成功: %v", err)
	}

	// 10. Rename
	renamedPath := filepath.Join(workDir, "note-renamed.txt")
	if err := c.Rename(ctx, textPath, renamedPath); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if _, err := os.Stat(textPath); !os.IsNotExist(err) {
		t.Errorf("Rename 后旧路径仍存在: %v", err)
	}
	if disk, err := os.ReadFile(renamedPath); err != nil || string(disk) != textContent {
		t.Fatalf("Rename 后新文件内容不一致: %q err=%v", disk, err)
	}
	fcRenamed, err := c.Read(ctx, renamedPath)
	if err != nil || fcRenamed.Content != textContent || fcRenamed.Name != "note-renamed.txt" {
		t.Errorf("Rename 后 Read = %+v err=%v", fcRenamed, err)
	}

	// 11. Delete file (+ deleting missing path errors)
	if err := c.Delete(ctx, renamedPath); err != nil {
		t.Fatalf("Delete file: %v", err)
	}
	if _, err := os.Stat(renamedPath); !os.IsNotExist(err) {
		t.Errorf("Delete 后文件仍存在: %v", err)
	}
	if err := c.Delete(ctx, renamedPath); err == nil {
		t.Errorf("删除不存在的路径应返回错误")
	}

	// 12. Delete directory recursively
	delDir := filepath.Join(workDir, "deldir")
	delFile := filepath.Join(delDir, "sub", "x.txt")
	if err := c.Write(ctx, delFile, "x", false); err != nil {
		t.Fatalf("准备待删除目录失败: %v", err)
	}
	if err := c.Delete(ctx, delDir); err != nil {
		t.Fatalf("Delete dir: %v", err)
	}
	if _, err := os.Stat(delDir); !os.IsNotExist(err) {
		t.Errorf("Delete 目录后仍存在: %v", err)
	}

	// 13. Error paths
	if _, err := c.Read(ctx, filepath.Join(workDir, "missing.txt")); err == nil {
		t.Errorf("Read 不存在的文件应返回错误")
	}
	if _, err := c.List(ctx, filepath.Join(workDir, "missing-dir")); err == nil {
		t.Errorf("List 不存在的目录应返回错误")
	}

	// Original fixture untouched.
	if disk, err := os.ReadFile(helloPath); err != nil || !bytes.Equal(disk, helloData) {
		t.Errorf("hello.txt 被意外修改: %q err=%v", disk, err)
	}
}
