package api

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"logos/internal/generator"
	"logos/internal/model"
)

func TestStableFilesRealPHPBindAgent(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php CLI not available")
	}
	dir := t.TempDir()
	code, _, _ := generator.StableAgent()
	agentPath := filepath.Join(dir, "tunnel_test.php")
	if err := os.WriteFile(agentPath, []byte(code), 0o644); err != nil {
		t.Fatalf("write agent: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	token := "phptok123"
	cmd := exec.Command(php, agentPath, "--bind", "127.0.0.1", strconv.Itoa(port), "--token", token)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start php agent: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})

	c := newCoreForTest(t, "headless", false)
	var cid string
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		id, derr := c.tunnels.DialConn(fmt.Sprintf("127.0.0.1:%d", port), 500*time.Millisecond, token)
		if derr == nil {
			cid = id
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if cid == "" {
		t.Fatalf("could not connect PHP bind agent (stderr: %s)", stderr.String())
	}
	t.Cleanup(func() { _ = c.tunnels.CloseConn(cid) })
	sess := prepareStableSession(t, c, "rev-"+cid)

	probe := filepath.Join(dir, "probe.txt")
	if err := os.WriteFile(probe, []byte("from host"), 0o644); err != nil {
		t.Fatalf("write probe: %v", err)
	}
	list, err := c.ListFiles(sess.ID, dir)
	if err != nil {
		t.Fatalf("ListFiles real php: %v", err)
	}
	found := false
	for _, e := range list {
		if e.Name == "probe.txt" && e.Type == "file" && e.Size == int64(len("from host")) {
			found = true
		}
	}
	if !found {
		t.Fatalf("probe.txt not in list: %+v", list)
	}
	fc, err := c.ReadFile(sess.ID, probe)
	if err != nil || fc.Content != "from host" {
		t.Fatalf("ReadFile real php = %+v, %v", fc, err)
	}

	sub := filepath.Join(dir, "sub")
	if err := c.Mkdir(sess.ID, sub); err != nil {
		t.Fatalf("Mkdir real php: %v", err)
	}
	binPath := filepath.Join(sub, "bin.dat")
	bin := bytes.Repeat([]byte{0x00, 0x01, 0xfe, 0xff, 'A'}, 40000)
	if err := c.WriteFile(sess.ID, binPath, base64.StdEncoding.EncodeToString(bin), true); err != nil {
		t.Fatalf("WriteFile real php: %v", err)
	}
	got, err := c.ReadFile(sess.ID, binPath)
	if err != nil || !got.Base64 || got.Size != int64(len(bin)) {
		t.Fatalf("ReadFile bin real php = size %d b64 %v err=%v", got.Size, got.Base64, err)
	}
	dec, _ := base64.StdEncoding.DecodeString(got.Content)
	if !bytes.Equal(dec, bin) {
		t.Fatalf("binary mismatch from real php agent")
	}
	renamed := filepath.Join(sub, "renamed.dat")
	if err := c.RenameFile(sess.ID, binPath, renamed); err != nil {
		t.Fatalf("RenameFile real php: %v", err)
	}
	if err := c.DeleteFile(sess.ID, renamed); err != nil {
		t.Fatalf("DeleteFile real php: %v", err)
	}
	if err := c.DeleteFile(sess.ID, sub); err != nil {
		t.Fatalf("DeleteFile dir real php: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("plain"), 0o644); err != nil {
		t.Fatalf("write note: %v", err)
	}
	if err := c.WriteFile(sess.ID, filepath.Join(dir, "note.txt"), "updated text", false); err != nil {
		t.Fatalf("WriteFile text real php: %v", err)
	}
	note, err := c.ReadFile(sess.ID, filepath.Join(dir, "note.txt"))
	if err != nil || strings.TrimSpace(note.Content) != "updated text" {
		t.Fatalf("note.txt after write = %+v, %v", note, err)
	}
	_ = model.FileEntry{}
}
