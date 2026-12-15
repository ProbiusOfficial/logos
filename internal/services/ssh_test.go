package services

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"logos/internal/model"
)

type fakeSSHServer struct {
	ln            net.Listener
	user          string
	pass          string
	authorizedKey ssh.PublicKey
	mu            sync.Mutex
	commands      []string
}

func startFakeSSH(t *testing.T, authorizedKey ssh.PublicKey) *fakeSSHServer {
	t.Helper()
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatalf("host signer: %v", err)
	}
	s := &fakeSSHServer{user: "dev", pass: "devpass", authorizedKey: authorizedKey}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if c.User() == s.user && string(pw) == s.pass {
				return nil, nil
			}
			return nil, errors.New("invalid credentials")
		},
	}
	if authorizedKey != nil {
		cfg.PublicKeyCallback = func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if c.User() == s.user && bytes.Equal(key.Marshal(), authorizedKey.Marshal()) {
				return nil, nil
			}
			return nil, errors.New("unknown public key")
		}
	}
	cfg.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s.ln = ln
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serveConn(c, cfg)
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return s
}

func (s *fakeSSHServer) serveConn(c net.Conn, cfg *ssh.ServerConfig) {
	_, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		_ = c.Close()
		return
	}
	go ssh.DiscardRequests(reqs)
	for newCh := range chans {
		if newCh.ChannelType() != "session" {
			_ = newCh.Reject(ssh.UnknownChannelType, "unknown channel type")
			continue
		}
		ch, requests, err := newCh.Accept()
		if err != nil {
			continue
		}
		go s.handleSession(ch, requests)
	}
}

func (s *fakeSSHServer) handleSession(ch ssh.Channel, requests <-chan *ssh.Request) {
	defer ch.Close()
	for req := range requests {
		if req.Type != "exec" {
			_ = req.Reply(false, nil)
			continue
		}
		var payload struct{ Command string }
		if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
			_ = req.Reply(false, nil)
			return
		}
		if err := req.Reply(true, nil); err != nil {
			return
		}
		s.mu.Lock()
		s.commands = append(s.commands, payload.Command)
		s.mu.Unlock()

		stdout, stderr := "", ""
		exit := 0
		switch payload.Command {
		case "id":
			stdout = "uid=0(root) gid=0(root)\n"
		case "fail":
			stderr = "boom\n"
			exit = 7
		case "both":
			stdout = "out"
			stderr = "err"
		case "sleep":
			time.Sleep(2 * time.Second)
		default:
			stdout = "ran:" + payload.Command
		}
		if stdout != "" {
			_, _ = ch.Write([]byte(stdout))
		}
		if stderr != "" {
			_, _ = ch.Stderr().Write([]byte(stderr))
		}
		_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(exit)}))
		return
	}
}

func (s *fakeSSHServer) conn(t *testing.T, auth string) model.ServiceConn {
	t.Helper()
	host, portStr, err := net.SplitHostPort(s.ln.Addr().String())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	port, _ := strconv.Atoi(portStr)
	return model.ServiceConn{
		Type:     "ssh",
		Host:     host,
		Port:     port,
		Auth:     auth,
		Username: s.user,
		Password: s.pass,
	}
}

func TestSSHPasswordExec(t *testing.T) {
	srv := startFakeSSH(t, nil)
	m := NewManager()
	ctx := context.Background()
	conn := srv.conn(t, "password")

	res, err := m.Call(ctx, conn, "exec", map[string]any{"command": "id"})
	if err != nil {
		t.Fatalf("exec id: %v", err)
	}
	if res.Data["stdout"] != "uid=0(root) gid=0(root)\n" || res.Data["stderr"] != "" || res.Data["exitCode"] != 0 {
		t.Fatalf("exec id = %+v", res.Data)
	}

	// Non-zero exit status must be surfaced in exitCode without a Go error.
	res, err = m.Call(ctx, conn, "exec", map[string]any{"command": "fail"})
	if err != nil {
		t.Fatalf("exec fail: %v", err)
	}
	if res.Data["exitCode"] != 7 || res.Data["stderr"] != "boom\n" || res.Data["stdout"] != "" {
		t.Fatalf("exec fail = %+v", res.Data)
	}

	// stdout and stderr are captured separately.
	res, err = m.Call(ctx, conn, "exec", map[string]any{"command": "both"})
	if err != nil {
		t.Fatalf("exec both: %v", err)
	}
	if res.Data["stdout"] != "out" || res.Data["stderr"] != "err" || res.Data["exitCode"] != 0 {
		t.Fatalf("exec both = %+v", res.Data)
	}

	res, err = m.Call(ctx, conn, "ping", nil)
	if err != nil {
		t.Fatalf("ping: %v", err)
	}
	if res.Data["message"] != "ok" {
		t.Fatalf("ping = %+v", res.Data)
	}

	if _, err := m.Call(ctx, conn, "exec", map[string]any{}); err == nil {
		t.Fatal("exec without command should fail")
	}
	if _, err := m.Call(ctx, conn, "bogus", nil); err == nil {
		t.Fatal("unknown op should fail")
	}
}

func TestSSHTestAndWrongPassword(t *testing.T) {
	srv := startFakeSSH(t, nil)
	m := NewManager()
	ctx := context.Background()
	conn := srv.conn(t, "password")

	tr, err := m.Test(ctx, conn)
	if err != nil {
		t.Fatalf("Test go error: %v", err)
	}
	if !tr.OK || tr.Message != "ssh ok" {
		t.Fatalf("Test = %+v", tr)
	}

	bad := conn
	bad.Password = "nope"
	tr, err = m.Test(ctx, bad)
	if err != nil {
		t.Fatalf("Test go error: %v", err)
	}
	if tr.OK || tr.Message == "" {
		t.Fatalf("Test wrong password = %+v", tr)
	}
	if _, err := m.Call(ctx, bad, "ping", nil); err == nil {
		t.Fatal("ping with wrong password should fail")
	}
}

func TestSSHKeyAuth(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate client key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	_ = pub
	srv := startFakeSSH(t, signer.PublicKey())
	m := NewManager()
	ctx := context.Background()

	// Unencrypted key.
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	keyPEM := string(pem.EncodeToMemory(block))
	conn := srv.conn(t, "key")
	conn.Password = ""
	conn.Key = keyPEM
	if res, err := m.Call(ctx, conn, "exec", map[string]any{"command": "id"}); err != nil {
		t.Fatalf("exec with key: %v", err)
	} else if res.Data["exitCode"] != 0 {
		t.Fatalf("exec with key = %+v", res.Data)
	}

	// Encrypted key using conn.Password as the passphrase.
	encBlock, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte("open sesame"))
	if err != nil {
		t.Fatalf("marshal encrypted key: %v", err)
	}
	encConn := srv.conn(t, "key")
	encConn.Key = string(pem.EncodeToMemory(encBlock))
	encConn.Password = "open sesame"
	if _, err := m.Call(ctx, encConn, "ping", nil); err != nil {
		t.Fatalf("ping with passphrase key: %v", err)
	}

	// Wrong passphrase must fail cleanly.
	badConn := encConn
	badConn.Password = "wrong"
	if _, err := m.Call(ctx, badConn, "ping", nil); err == nil {
		t.Fatal("expected error with wrong key passphrase")
	}

	// Missing key material must fail cleanly.
	noKey := srv.conn(t, "key")
	noKey.Key = ""
	noKey.Password = ""
	if _, err := m.Call(ctx, noKey, "ping", nil); err == nil {
		t.Fatal("expected error when key is empty")
	}
}

func TestSSHExecTimeout(t *testing.T) {
	srv := startFakeSSH(t, nil)
	m := NewManager()
	conn := srv.conn(t, "password")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := m.Call(ctx, conn, "exec", map[string]any{"command": "sleep"})
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !strings.Contains(err.Error(), "超时") && !strings.Contains(err.Error(), "deadline") {
		t.Fatalf("unexpected timeout error: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("exec timeout took too long: %v", elapsed)
	}
}

func TestParseSSHPrivateKeyErrors(t *testing.T) {
	if _, err := parseSSHPrivateKey("not a pem", ""); err == nil {
		t.Fatal("expected error for garbage key")
	}
}
