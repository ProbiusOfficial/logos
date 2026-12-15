package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"logos/internal/model"
	"logos/internal/update"
)

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func newUpdateManifestServer(t *testing.T, files map[string][]byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		data, ok := files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func manifestForTest(version string, asset string, data []byte, patch *update.Patch) []byte {
	app := map[string]any{
		"version": version,
		"asset":   asset,
		"size":    len(data),
		"sha256":  sha256Hex(data),
		"patches": []any{},
	}
	if patch != nil {
		app["patches"] = []any{map[string]any{
			"from": patch.From, "asset": patch.Asset, "size": patch.Size, "sha256": patch.SHA256,
		}}
	}
	doc := map[string]any{
		"schema":    1,
		"generated": "2026-12-15T00:00:00Z",
		"channels": map[string]any{
			update.ChannelKey(goruntime.GOOS, goruntime.GOARCH): map[string]any{"app": app},
		},
	}
	b, _ := json.Marshal(doc)
	return b
}

func TestCheckUpdateOfflineSkipsNetwork(t *testing.T) {
	c := newCoreForTest(t, "desktop", false)
	s := c.GetSettings()
	s.Offline = true
	if err := c.SaveSettings(s); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	t.Setenv("LOGOS_UPDATE_URL", "http://127.0.0.1:1/manifest.json")
	st := c.CheckUpdate()
	if st.HasUpdate || !strings.Contains(st.Note, "离线模式") {
		t.Fatalf("offline status = %+v", st)
	}
	if err := c.ApplyUpdate(); err == nil || !strings.Contains(err.Error(), "离线模式") {
		t.Fatalf("offline ApplyUpdate err = %v", err)
	}
}

func TestCheckUpdateAgainstManifest(t *testing.T) {
	next := []byte("logos-next-binary")
	srv := newUpdateManifestServer(t, map[string][]byte{
		"manifest.json": manifestForTest("0.2.0", "logos.exe", next, nil),
	})
	t.Setenv("LOGOS_UPDATE_URL", srv.URL+"/manifest.json")
	c := newCoreForTest(t, "desktop", false)
	st := c.CheckUpdate()
	if !st.HasUpdate || st.Latest != "0.2.0" || st.Current != "0.1.0" ||
		st.Channel != update.ChannelKey(goruntime.GOOS, goruntime.GOARCH) ||
		st.DownloadSize != int64(len(next)) || st.FullSize != int64(len(next)) {
		t.Fatalf("unexpected status: %+v", st)
	}
	if !strings.Contains(st.Note, "完整程序") {
		t.Fatalf("note = %q", st.Note)
	}
	if st.UpdateMode != "in-place" || !st.CanAutoUpdate {
		t.Fatalf("update mode = %+v", st)
	}

	// HTTP error becomes a readable note rather than a panic.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusServiceUnavailable)
	}))
	defer bad.Close()
	t.Setenv("LOGOS_UPDATE_URL", bad.URL+"/manifest.json")
	st = c.CheckUpdate()
	if st.HasUpdate || !strings.Contains(st.Note, "503") {
		t.Fatalf("error status = %+v", st)
	}
}

func TestApplyUpdateReplacesExeAndRelaunches(t *testing.T) {
	oldBin := []byte("logos-old-binary")
	nextBin := []byte("logos-new-binary-payload")
	srv := newUpdateManifestServer(t, map[string][]byte{
		"manifest.json": manifestForTest("0.2.0", "logos.exe", nextBin, nil),
		"logos.exe":     nextBin,
	})
	t.Setenv("LOGOS_UPDATE_URL", srv.URL+"/manifest.json")

	dir := t.TempDir()
	target := filepath.Join(dir, "logos.exe")
	if err := os.WriteFile(target, oldBin, 0o755); err != nil {
		t.Fatal(err)
	}
	c := newCoreForTest(t, "desktop", false)
	c.updateExe = func() (string, error) { return target, nil }
	var gotExe, gotDir string
	var gotArgs []string
	exitCode := -1
	c.updateRelaunch = func(exe string, args []string, workDir string) error {
		gotExe, gotArgs, gotDir = exe, args, workDir
		return nil
	}
	c.updateExit = func(code int) { exitCode = code }
	var events []model.Event
	c.SetEmitter(func(ev model.Event) { events = append(events, ev) })

	if err := c.ApplyUpdate(); err != nil {
		t.Fatalf("ApplyUpdate: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(got, nextBin) {
		t.Fatalf("target content = %q err=%v", got, err)
	}
	backup, err := os.ReadFile(target + ".old")
	if err != nil || !bytes.Equal(backup, oldBin) {
		t.Fatalf("backup = %q err=%v", backup, err)
	}
	if gotExe != target || gotDir != dir {
		t.Fatalf("relaunch got exe=%q dir=%q", gotExe, gotDir)
	}
	if !strings.Contains(strings.Join(gotArgs, " "), "--after-update=") {
		t.Fatalf("relaunch args = %v", gotArgs)
	}
	if exitCode != 0 {
		t.Fatalf("exit code = %d", exitCode)
	}
	phases := map[string]bool{}
	for _, ev := range events {
		if ev.Kind == "update" {
			phases[fmt.Sprint(ev.Data["phase"])] = true
		}
	}
	for _, want := range []string{"start", "download", "verify", "install", "restart"} {
		if !phases[want] {
			t.Fatalf("missing update phase %q in %v", want, phases)
		}
	}
	timeline := c.ListTimeline(20, "")
	found := false
	for _, ev := range timeline {
		if ev.Action == "update" && strings.Contains(ev.Summary, "已更新到 0.2.0") {
			found = true
		}
	}
	if !found {
		t.Fatalf("update success not audited: %+v", timeline)
	}
}

func TestApplyUpdateAlreadyLatest(t *testing.T) {
	cur := []byte("same-version")
	srv := newUpdateManifestServer(t, map[string][]byte{
		"manifest.json": manifestForTest("0.1.0", "logos.exe", cur, nil),
	})
	t.Setenv("LOGOS_UPDATE_URL", srv.URL+"/manifest.json")
	c := newCoreForTest(t, "desktop", false)
	if err := c.ApplyUpdate(); err == nil || !strings.Contains(err.Error(), "已是最新版本") {
		t.Fatalf("err = %v", err)
	}
}
