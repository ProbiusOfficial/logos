package update

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	fixtureOldB64   = "TG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4xLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4xLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4xLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4xLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4xLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4xLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4xLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4xLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4xLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4xLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4xLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4xLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4xLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4xLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4xLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4xLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4xLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4xLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4xLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4xLjAKAAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8gISIjJCUmJygpKissLS4vMDEyMzQ1Njc4OTo7PD0+P0BBQkNERUZHSElKS0xNTk9QUVJTVFVWV1hZWltcXV5fYGFiY2RlZmdoaWprbG1ub3BxcnN0dXZ3eHl6e3x9fn+AgYKDhIWGh4iJiouMjY6PkJGSk5SVlpeYmZqbnJ2en6ChoqOkpaanqKmqq6ytrq+wsbKztLW2t7i5uru8vb6/wMHCw8TFxsfIycrLzM3Oz9DR0tPU1dbX2Nna29zd3t/g4eLj5OXm5+jp6uvs7e7v8PHy8/T19vf4+fr7/P3+/w=="
	fixtureNewB64   = "TG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4yLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4yLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4yLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4yLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4yLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4yLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4yLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4yLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4yLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4yLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4yLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4yLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4yLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4yLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4yLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4yLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4yLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4yLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4yLjAKTG9nb3MgaW5jcmVtZW50YWwgdXBkYXRlIHRlc3QgcGF5bG9hZCB2MC4yLjAKAAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8gISIjJCUmJygpKissLS4vMDEyMzQ1Njc4OTo7PD0+P0BBQkNERUZHSElKS0xNTk9QUVJTVFVWV1hZWltcXV5fYGFiY2RlZmdoaWprbG1ub3BxcnN0dXZ3eHl6e3x9fn+AgYKDhIWGh4iJiouMjY6PkJGSk5SVlpeYmZqbnJ2en6ChoqOkpaanqKmqq6ytrq+wsbKztLW2t7i5uru8vb6/wMHCw8TFxsfIycrLzM3Oz9DR0tPU1dbX2Nna29zd3t/g4eLj5OXm5+jp6uvs7e7v8PHy8/T19vf4+fr7/P3+/3RhaWwK"
	fixturePatchB64 = "QlNESUZGNDAsAAAAAAAAADMAAAAAAAAAiQQAAAAAAABCWmg5MUFZJlNZNtOoqQAABkBAVggEACAAIZPQgwAg3qbxdyRThQkDbTqKkEJaaDkxQVkmU1mqfhBVAAAC0ADgAAJAAAggADDNAJqiadi2lgPcVqXxdyRThQkKp+EFUEJaaDkxQVkmU1k60RDWAAACQYAAECAkBAAgADDNAMGmMHF3JFOFCQOtEQ1g"
)

func fixtureBytes(t *testing.T) (old, next, patch []byte) {
	t.Helper()
	dec := func(s string) []byte {
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			t.Fatalf("decode fixture: %v", err)
		}
		return b
	}
	return dec(fixtureOldB64), dec(fixtureNewB64), dec(fixturePatchB64)
}

func shaHex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.1.0", "0.1.0", 0},
		{"v0.1.0", "0.1.0", 0},
		{"0.1.0+build7", "0.1.0", 0},
		{"0.1.1", "0.1.0", 1},
		{"0.1.0", "0.2.0", -1},
		{"0.1.0-rc1", "0.1.0", -1},
		{"0.1.0", "0.1.0-rc1", 1},
		{"1.0", "1.0.0", 0},
		{"0.10.0", "0.9.9", 1},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareVersions(%q,%q)=%d want %d", tc.a, tc.b, got, tc.want)
		}
	}
	if got := BaseVersion("v0.1.0+dev"); got != "0.1.0" {
		t.Errorf("BaseVersion = %q", got)
	}
}

func TestApplyBSDiffFixture(t *testing.T) {
	old, next, patch := fixtureBytes(t)
	got, err := ApplyBSDiff(old, patch)
	if err != nil {
		t.Fatalf("ApplyBSDiff: %v", err)
	}
	if !bytes.Equal(got, next) {
		t.Fatalf("patched output mismatch")
	}
	if _, err := ApplyBSDiff(old, []byte("not a patch")); err == nil {
		t.Fatal("expected error for invalid patch")
	}
	bad := append([]byte(nil), patch...)
	bad[0] = 'X'
	if _, err := ApplyBSDiff(old, bad); err == nil {
		t.Fatal("expected error for bad magic")
	}
}

func validManifestJSON(appJSON string) string {
	return fmt.Sprintf(`{"schema":1,"generated":"2026-12-15T00:00:00Z","channels":{"windows-amd64":{"app":%s}}}`, appJSON)
}

func TestParseManifestValidation(t *testing.T) {
	old, next, patch := fixtureBytes(t)
	app := fmt.Sprintf(`{"version":"0.2.0","asset":"logos.exe","size":%d,"sha256":%q,"patches":[{"from":"0.1.0","asset":"logos-0.1.0-to-0.2.0-win64.bsdiff","size":%d,"sha256":%q}]}`,
		len(next), shaHex(next), len(patch), shaHex(patch))
	if _, err := ParseManifest([]byte(validManifestJSON(app))); err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}
	if _, err := ParseManifest([]byte(`{"schema":2,"channels":{}}`)); err == nil {
		t.Fatal("schema 2 must be rejected")
	}
	badAsset := strings.Replace(app, `"asset":"logos.exe"`, `"asset":"../logos.exe"`, 1)
	if _, err := ParseManifest([]byte(validManifestJSON(badAsset))); err == nil {
		t.Fatal("path traversal asset must be rejected")
	}
	badSHA := strings.Replace(app, shaHex(next), "deadbeef", 1)
	if _, err := ParseManifest([]byte(validManifestJSON(badSHA))); err == nil {
		t.Fatal("bad sha must be rejected")
	}
	sameFrom := strings.Replace(app, `"from":"0.1.0"`, `"from":"0.2.0"`, 1)
	if _, err := ParseManifest([]byte(validManifestJSON(sameFrom))); err == nil {
		t.Fatal("patch from same version must be rejected")
	}
	_ = old
}

func releaseServer(t *testing.T, old, next, patch []byte, opts ...func(m map[string][]byte)) (*httptest.Server, map[string][]byte) {
	t.Helper()
	app := fmt.Sprintf(`{"version":"0.2.0","asset":"logos.exe","size":%d,"sha256":%q,"patches":[{"from":"0.1.0","asset":"logos-0.1.0-to-0.2.0-win64.bsdiff","size":%d,"sha256":%q}]}`,
		len(next), shaHex(next), len(patch), shaHex(patch))
	files := map[string][]byte{
		"manifest.json":                     []byte(validManifestJSON(app)),
		"logos.exe":                         next,
		"logos-0.1.0-to-0.2.0-win64.bsdiff": patch,
	}
	for _, fn := range opts {
		fn(files)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		data, ok := files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
	}))
	t.Cleanup(srv.Close)
	return srv, files
}

func TestCheckAndStageIncremental(t *testing.T) {
	old, next, patch := fixtureBytes(t)
	srv, _ := releaseServer(t, old, next, patch)
	client := NewClient(srv.URL+"/manifest.json", "logos-test", nil)
	work := t.TempDir()
	st, err := client.Check("0.1.0", "windows", "amd64", work)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !st.HasUpdate || st.Latest != "0.2.0" || st.PatchAsset != "logos-0.1.0-to-0.2.0-win64.bsdiff" ||
		st.DownloadSize != int64(len(patch)) || st.FullSize != int64(len(next)) || !st.CanAutoUpdate {
		t.Fatalf("unexpected status: %+v", st)
	}
	if !strings.Contains(st.Note, "增量") {
		t.Fatalf("note should mention incremental: %q", st.Note)
	}
	st2, err := client.Check("0.2.0", "windows", "amd64", work)
	if err != nil || st2.HasUpdate || st2.Note != "已是最新版本" {
		t.Fatalf("same version status: %+v err=%v", st2, err)
	}
	st3, err := client.Check("0.3.0", "windows", "amd64", work)
	if err != nil || st3.HasUpdate || !strings.Contains(st3.Note, "旧") {
		t.Fatalf("older remote status: %+v err=%v", st3, err)
	}
	if _, err := client.Check("0.1.0", "linux", "arm64", work); err == nil || !strings.Contains(err.Error(), "linux-arm64") {
		t.Fatalf("missing channel error = %v", err)
	}

	m, err := client.FetchManifest()
	if err != nil {
		t.Fatalf("FetchManifest: %v", err)
	}
	cur := filepath.Join(t.TempDir(), "logos.exe")
	if err := os.WriteFile(cur, old, 0o755); err != nil {
		t.Fatal(err)
	}
	var phases []string
	staging := filepath.Join(t.TempDir(), "stage")
	nextPath, err := client.Stage(m, st, cur, staging, func(phase string, pct int, msg string) {
		phases = append(phases, fmt.Sprintf("%s:%d:%s", phase, pct, msg))
	})
	if err != nil {
		t.Fatalf("Stage: %v", err)
	}
	got, err := os.ReadFile(nextPath)
	if err != nil || !bytes.Equal(got, next) {
		t.Fatalf("staged file mismatch err=%v", err)
	}
	joined := strings.Join(phases, "|")
	if !strings.Contains(joined, "差分补丁") || strings.Contains(joined, "完整程序") {
		t.Fatalf("expected incremental patch path, phases=%s", joined)
	}
}

func TestStageFallsBackToFull(t *testing.T) {
	old, next, patch := fixtureBytes(t)
	// Corrupt the patch payload -> hash mismatch -> fall back to full asset.
	srv, _ := releaseServer(t, old, next, patch, func(m map[string][]byte) {
		bad := append([]byte(nil), patch...)
		bad[len(bad)-1] ^= 0xff
		m["logos-0.1.0-to-0.2.0-win64.bsdiff"] = bad
	})
	client := NewClient(srv.URL+"/manifest.json", "logos-test", nil)
	client.Tries = 1
	work := t.TempDir()
	st, err := client.Check("0.1.0", "windows", "amd64", work)
	if err != nil {
		t.Fatal(err)
	}
	m, err := client.FetchManifest()
	if err != nil {
		t.Fatal(err)
	}
	cur := filepath.Join(t.TempDir(), "logos.exe")
	_ = os.WriteFile(cur, old, 0o755)
	var sawFallback bool
	nextPath, err := client.Stage(m, st, cur, filepath.Join(t.TempDir(), "stage"), func(phase string, pct int, msg string) {
		if strings.Contains(msg, "改用完整程序") {
			sawFallback = true
		}
	})
	if err != nil {
		t.Fatalf("Stage fallback: %v", err)
	}
	got, _ := os.ReadFile(nextPath)
	if !bytes.Equal(got, next) || !sawFallback {
		t.Fatalf("expected full fallback, got seen=%v match=%v", sawFallback, bytes.Equal(got, next))
	}
}

func TestDownloadResumeMirrorAndVerify(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), 4096) // 64 KiB
	sum := shaHex(payload)
	var mu sync.Mutex
	rangeSeen := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			_, _ = w.Write([]byte(`{"schema":1,"channels":{}}`))
		case "/asset.bin":
			if r.Header.Get("Range") != "" {
				mu.Lock()
				rangeSeen = true
				mu.Unlock()
			}
			http.ServeContent(w, r, "asset.bin", time.Time{}, bytes.NewReader(payload))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client := NewClient(srv.URL+"/manifest.json", "logos-test", nil)
	client.Tries = 1

	dst := filepath.Join(t.TempDir(), "asset.bin")
	if err := os.WriteFile(dst+".part", payload[:20000], 0o644); err != nil {
		t.Fatal(err)
	}
	lastPct := -1
	if err := client.Download("asset.bin", dst, sum, int64(len(payload)), func(pct int, read, total int64) {
		lastPct = pct
	}); err != nil {
		t.Fatalf("Download: %v", err)
	}
	got, _ := os.ReadFile(dst)
	if !bytes.Equal(got, payload) {
		t.Fatalf("downloaded content mismatch")
	}
	if !rangeSeen {
		t.Fatal("expected Range resume request")
	}
	if lastPct != 100 {
		t.Fatalf("final progress = %d", lastPct)
	}
	if _, err := os.Stat(dst + ".part"); !os.IsNotExist(err) {
		t.Fatal(".part should be renamed away")
	}

	// Hash mismatch must fail and not leave a bad artifact behind.
	badDst := filepath.Join(t.TempDir(), "bad.bin")
	if err := client.Download("asset.bin", badDst, strings.Repeat("0", 64), int64(len(payload)), nil); err == nil {
		t.Fatal("expected checksum failure")
	}
	if _, err := os.Stat(badDst); !os.IsNotExist(err) {
		t.Fatal("bad download should be removed")
	}

	// Mirror fallback when the primary asset is missing.
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/asset.bin" {
			http.ServeContent(w, r, "asset.bin", time.Time{}, bytes.NewReader(payload))
			return
		}
		http.NotFound(w, r)
	}))
	defer mirror.Close()
	mirrorClient := NewClient(srv.URL+"/missing/manifest.json", "logos-test", []string{mirror.URL})
	mirrorClient.Tries = 1
	mirrorDst := filepath.Join(t.TempDir(), "m.bin")
	if err := mirrorClient.Download("asset.bin", mirrorDst, sum, int64(len(payload)), nil); err != nil {
		t.Fatalf("mirror Download: %v", err)
	}
	got, _ = os.ReadFile(mirrorDst)
	if !bytes.Equal(got, payload) {
		t.Fatal("mirror content mismatch")
	}
}

func TestReplaceExeAndInterruptedRecovery(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "logos.exe")
	next := filepath.Join(dir, "staged.exe")
	_ = os.WriteFile(target, []byte("old-binary"), 0o755)
	_ = os.WriteFile(next, []byte("new-binary"), 0o755)
	if err := ReplaceExe(target, next); err != nil {
		t.Fatalf("ReplaceExe: %v", err)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "new-binary" {
		t.Fatalf("target = %q", got)
	}
	backup, err := os.ReadFile(target + ".old")
	if err != nil || string(backup) != "old-binary" {
		t.Fatalf("backup = %q err=%v", backup, err)
	}
	if _, err := os.Stat(target + ".new"); !os.IsNotExist(err) {
		t.Fatal(".new should not remain")
	}

	// Simulate interruption where target is missing but .old exists.
	_ = os.Remove(target)
	_ = os.WriteFile(next, []byte("newer-binary"), 0o755)
	if err := ReplaceExe(target, next); err != nil {
		t.Fatalf("ReplaceExe recovery: %v", err)
	}
	got, _ = os.ReadFile(target)
	if string(got) != "newer-binary" {
		t.Fatalf("recovered target = %q", got)
	}
}

func TestCheckManifestCompatibility(t *testing.T) {
	m := &Manifest{Schema: 1, Channels: map[string]Channel{
		"windows-amd64": {App: App{Version: "0.2.0", Asset: "logos.exe", Size: 10, SHA256: strings.Repeat("a", 64)}},
	}}
	st, err := CheckManifest(m, "0.1.0", "windows", "amd64", t.TempDir())
	if err != nil || !st.HasUpdate || st.PatchAsset != "" || st.DownloadSize != 10 {
		t.Fatalf("status = %+v err=%v", st, err)
	}
}
