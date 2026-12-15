package services

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"logos/internal/model"
)

// parseSSHPrivateKey parses an unencrypted private key first; when that fails
// and a passphrase is available (conn.Password for auth=="key"), it retries
// with ssh.ParsePrivateKeyWithPassphrase.
func parseSSHPrivateKey(keyPEM, passphrase string) (ssh.Signer, error) {
	b := []byte(strings.ReplaceAll(keyPEM, "\r\n", "\n"))
	signer, err := ssh.ParsePrivateKey(b)
	if err == nil {
		return signer, nil
	}
	if passphrase != "" {
		if s2, err2 := ssh.ParsePrivateKeyWithPassphrase(b, []byte(passphrase)); err2 == nil {
			return s2, nil
		}
	}
	var missing *ssh.PassphraseMissingError
	if errors.As(err, &missing) {
		if passphrase == "" {
			return nil, errors.New("SSH 私钥已加密，请在密码字段填写私钥口令")
		}
		return nil, errors.New("SSH 私钥口令不正确")
	}
	return nil, fmt.Errorf("解析 SSH 私钥失败: %w", err)
}

// sshConnect dials and authenticates an SSH client. The returned cleanup
// function closes the client and stops the context watcher; callers must
// always invoke it.
func sshConnect(ctx context.Context, conn model.ServiceConn) (*ssh.Client, func(), error) {
	addr, err := serviceAddr(conn, "ssh")
	if err != nil {
		return nil, nil, err
	}
	d, err := newDialer(conn, callTimeout)
	if err != nil {
		return nil, nil, err
	}
	raw, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, nil, fmt.Errorf("SSH 连接失败: %w", err)
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = raw.SetDeadline(dl)
	}

	user := strings.TrimSpace(conn.Username)
	if user == "" {
		user = "root"
	}
	auths := make([]ssh.AuthMethod, 0, 2)
	useKey := conn.Auth == "key" || (strings.TrimSpace(conn.Key) != "" && conn.Auth != "password")
	if useKey {
		if strings.TrimSpace(conn.Key) == "" {
			_ = raw.Close()
			return nil, nil, errors.New("SSH 认证方式为 key，但未提供私钥")
		}
		signer, perr := parseSSHPrivateKey(conn.Key, conn.Password)
		if perr != nil {
			_ = raw.Close()
			return nil, nil, perr
		}
		auths = append(auths, ssh.PublicKeys(signer))
	} else if conn.Password != "" || conn.Auth == "password" {
		auths = append(auths, ssh.Password(conn.Password))
	}

	cfg := &ssh.ClientConfig{
		User: user,
		Auth: auths,
		// 这是面向授权渗透测试的离线/内网工具：内网靶机常用自签名或未知主机密钥，
		// 因此接受任意主机密钥（不做 known_hosts 校验）。仅应在用户明确授权的
		// 测试目标上使用，不要用于不受信任的网络环境。
		HostKeyCallback: func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			return nil
		},
		Timeout: remainingTimeout(ctx, 10*time.Second),
	}

	stop := make(chan struct{})
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		select {
		case <-ctx.Done():
			_ = raw.Close()
		case <-stop:
		}
	}()

	cc, chans, reqs, err := ssh.NewClientConn(raw, addr, cfg)
	if err != nil {
		close(stop)
		_ = raw.Close()
		<-watchDone
		return nil, nil, fmt.Errorf("SSH 握手或认证失败: %w", err)
	}
	_ = raw.SetDeadline(time.Time{})
	client := ssh.NewClient(cc, chans, reqs)

	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			_ = client.Close()
			close(stop)
			<-watchDone
		})
	}
	return client, cleanup, nil
}

func sshCall(ctx context.Context, conn model.ServiceConn, op string, params map[string]any) (map[string]any, error) {
	switch op {
	case "exec":
		return sshExec(ctx, conn, params)
	case "ping":
		return sshPing(ctx, conn)
	default:
		return nil, fmt.Errorf("ssh 不支持的操作: %s", op)
	}
}

func sshPing(ctx context.Context, conn model.ServiceConn) (map[string]any, error) {
	client, cleanup, err := sshConnect(ctx, conn)
	if err != nil {
		return nil, err
	}
	_ = client
	cleanup()
	return map[string]any{"message": "ok"}, nil
}

func testSSH(ctx context.Context, conn model.ServiceConn) (string, error) {
	client, cleanup, err := sshConnect(ctx, conn)
	if err != nil {
		return "", err
	}
	_ = client
	cleanup()
	return "ssh ok", nil
}

func sshExec(ctx context.Context, conn model.ServiceConn, params map[string]any) (map[string]any, error) {
	command, ok := paramString(params, "command")
	if !ok || strings.TrimSpace(command) == "" {
		return nil, errors.New("缺少 command 参数")
	}
	client, cleanup, err := sshConnect(ctx, conn)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	sess, err := client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("SSH 创建会话失败: %w", err)
	}
	defer func() { _ = sess.Close() }()

	var stdout, stderr bytes.Buffer
	sess.Stdout = &stdout
	sess.Stderr = &stderr

	done := make(chan error, 1)
	go func() { done <- sess.Run(command) }()

	var runErr error
	select {
	case runErr = <-done:
	case <-ctx.Done():
		_ = client.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
		}
		return nil, fmt.Errorf("SSH 命令执行超时或被取消: %w", ctx.Err())
	}

	exitCode := 0
	if runErr != nil {
		var exitErr *ssh.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitStatus()
		} else {
			return nil, fmt.Errorf("SSH 命令执行失败: %w", runErr)
		}
	}
	return map[string]any{
		"stdout":   stdout.String(),
		"stderr":   stderr.String(),
		"exitCode": exitCode,
	}, nil
}
