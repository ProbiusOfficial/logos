package plugins

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func requirePython(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("python"); err != nil {
		t.Skip("python not in PATH; skipping plugin execution test")
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestInstallSamplesAndList(t *testing.T) {
	dir := t.TempDir()
	h := NewHost(dir)
	if err := h.InstallSamples(); err != nil {
		t.Fatalf("InstallSamples: %v", err)
	}
	if err := h.InstallSamples(); err != nil {
		t.Fatalf("InstallSamples (second call): %v", err)
	}

	// Every embedded sample file must exist on disk.
	for _, rel := range []string{
		"flag-collector/plugin.json",
		"flag-collector/main.py",
		"report-export/plugin.json",
		"report-export/main.py",
	} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("sample file missing %s: %v", rel, err)
		}
	}

	list := h.List()
	if len(list) != 2 {
		t.Fatalf("List len = %d, want 2: %+v", len(list), list)
	}
	if list[0].ID != "flag-collector" || list[1].ID != "report-export" {
		t.Fatalf("List not sorted by id: %q, %q", list[0].ID, list[1].ID)
	}

	_, pythonErr := exec.LookPath("python")
	wantStatus := "ready"
	if pythonErr != nil {
		wantStatus = "error"
	}

	fc := list[0]
	if fc.Name != "Flag 收集器" || fc.Version == "" || fc.Description == "" || fc.Runtime != "python" {
		t.Fatalf("unexpected flag-collector info: %+v", fc)
	}
	if !fc.Enabled || !fc.Builtin || fc.Status != wantStatus {
		t.Fatalf("flag-collector flags: enabled=%v builtin=%v status=%q (want status %q)", fc.Enabled, fc.Builtin, fc.Status, wantStatus)
	}
	if !reflect.DeepEqual(fc.Actions, []string{"scan"}) {
		t.Fatalf("flag-collector actions = %v", fc.Actions)
	}
	if fc.Path != filepath.Join(dir, "flag-collector") {
		t.Fatalf("flag-collector path = %q", fc.Path)
	}

	re := list[1]
	if re.Name != "报告导出" || !re.Enabled || !re.Builtin || re.Status != wantStatus {
		t.Fatalf("unexpected report-export info: %+v", re)
	}
	if !reflect.DeepEqual(re.Actions, []string{"export"}) {
		t.Fatalf("report-export actions = %v", re.Actions)
	}

	// InstallSamples must not overwrite existing user copies.
	customPath := filepath.Join(dir, "report-export", "main.py")
	writeFile(t, customPath, "# user customized\n")
	customExtra := filepath.Join(dir, "report-export", "notes.txt")
	writeFile(t, customExtra, "keep me")
	if err := h.InstallSamples(); err != nil {
		t.Fatalf("InstallSamples after edit: %v", err)
	}
	data, _ := os.ReadFile(customPath)
	if string(data) != "# user customized\n" {
		t.Fatalf("InstallSamples overwrote user file: %q", string(data))
	}
	data, _ = os.ReadFile(customExtra)
	if string(data) != "keep me" {
		t.Fatalf("InstallSamples changed extra file: %q", string(data))
	}
}

func toStrings(t *testing.T, v any) []string {
	t.Helper()
	raw, ok := v.([]any)
	if !ok {
		t.Fatalf("value is %T, want []any", v)
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		s, ok := item.(string)
		if !ok {
			t.Fatalf("list item is %T, want string", item)
		}
		out = append(out, s)
	}
	return out
}

func TestInvokeSamples(t *testing.T) {
	requirePython(t)
	dir := t.TempDir()
	h := NewHost(dir)
	if err := h.InstallSamples(); err != nil {
		t.Fatalf("InstallSamples: %v", err)
	}
	ctx := context.Background()

	// flag-collector scan
	res, err := h.Invoke(ctx, "flag-collector", "scan", map[string]any{
		"text": "first flag{alpha_1} then CTF{beta-2} dup flag{alpha_1} upper FLAG{Upper} low ctf{low}",
	})
	if err != nil {
		t.Fatalf("Invoke flag-collector: %v", err)
	}
	if !res.OK {
		t.Fatalf("flag-collector result not ok: %+v", res)
	}
	if !strings.Contains(res.Output, "Flag") {
		t.Fatalf("flag-collector output = %q", res.Output)
	}
	gotFlags := toStrings(t, res.Data["flags"])
	wantFlags := []string{"flag{alpha_1}", "CTF{beta-2}", "FLAG{Upper}", "ctf{low}"}
	if !reflect.DeepEqual(gotFlags, wantFlags) {
		t.Fatalf("flags = %v, want %v", gotFlags, wantFlags)
	}

	// no flags -> empty list, still ok
	res, err = h.Invoke(ctx, "flag-collector", "scan", map[string]any{"text": "nothing to see"})
	if err != nil || !res.OK {
		t.Fatalf("flag-collector empty = (%+v, %v)", res, err)
	}
	if flags := toStrings(t, res.Data["flags"]); len(flags) != 0 {
		t.Fatalf("expected no flags, got %v", flags)
	}

	// nil params must not fail
	res, err = h.Invoke(ctx, "flag-collector", "scan", nil)
	if err != nil || !res.OK {
		t.Fatalf("flag-collector nil params = (%+v, %v)", res, err)
	}

	// report-export with timeline
	res, err = h.Invoke(ctx, "report-export", "export", map[string]any{
		"timeline": []any{
			map[string]any{"ts": int64(1700000000000), "actor": "human", "action": "exec", "summary": "whoami → www-data", "ok": true},
			map[string]any{"ts": int64(1700000060000), "actor": "ai", "action": "file.list", "summary": "/var/www/html → 6 项", "ok": false},
			"plain string item",
		},
	})
	if err != nil {
		t.Fatalf("Invoke report-export: %v", err)
	}
	if !res.OK {
		t.Fatalf("report-export result not ok: %+v", res)
	}
	md, _ := res.Data["markdown"].(string)
	for _, want := range []string{
		"# 时间线摘要",
		"- ",
		"`human`",
		"**exec**",
		"whoami → www-data",
		"[OK]",
		"[ERR]",
		"/var/www/html → 6 项",
		"plain string item",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown missing %q:\n%s", want, md)
		}
	}
	if res.Output == "" {
		t.Fatal("report-export output is empty")
	}

	// report-export with plain text fallback
	res, err = h.Invoke(ctx, "report-export", "export", map[string]any{
		"text": "line one\n\nline two\n",
	})
	if err != nil || !res.OK {
		t.Fatalf("report-export text = (%+v, %v)", res, err)
	}
	md, _ = res.Data["markdown"].(string)
	if !strings.Contains(md, "- line one") || !strings.Contains(md, "- line two") {
		t.Fatalf("text markdown unexpected:\n%s", md)
	}
}

func TestDisabledAndInvalidPlugins(t *testing.T) {
	dir := t.TempDir()
	h := NewHost(dir)
	if err := h.InstallSamples(); err != nil {
		t.Fatalf("InstallSamples: %v", err)
	}
	ctx := context.Background()

	if err := h.SetEnabled("flag-collector", false); err != nil {
		t.Fatalf("SetEnabled(false): %v", err)
	}

	// State persists across Host instances and is read from .state.json.
	h2 := NewHost(dir)
	list := h2.List()
	for _, p := range list {
		if p.ID == "flag-collector" {
			if p.Enabled || p.Status != "disabled" {
				t.Fatalf("flag-collector after disable: enabled=%v status=%q", p.Enabled, p.Status)
			}
		}
		if p.ID == "report-export" && !p.Enabled {
			t.Fatalf("report-export should remain enabled: %+v", p)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".state.json")); err != nil {
		t.Fatalf(".state.json not written: %v", err)
	}

	res, err := h2.Invoke(ctx, "flag-collector", "scan", map[string]any{"text": "flag{x}"})
	if err == nil {
		t.Fatal("Invoke on disabled plugin should return an error")
	}
	if res.OK || res.Error == "" {
		t.Fatalf("Invoke on disabled plugin result = %+v", res)
	}

	// Unknown action, unknown plugin, unknown plugin state toggle.
	if _, err := h2.Invoke(ctx, "report-export", "nope", nil); err == nil {
		t.Fatal("Invoke with unsupported action should fail")
	}
	if _, err := h2.Invoke(ctx, "ghost", "scan", nil); err == nil {
		t.Fatal("Invoke on unknown plugin should fail")
	}
	if err := h2.SetEnabled("ghost", true); err == nil {
		t.Fatal("SetEnabled on unknown plugin should fail")
	}

	// Re-enable.
	if err := h2.SetEnabled("flag-collector", true); err != nil {
		t.Fatalf("SetEnabled(true): %v", err)
	}
	for _, p := range h2.List() {
		if p.ID == "flag-collector" {
			if !p.Enabled || p.Status == "disabled" {
				t.Fatalf("flag-collector after re-enable: %+v", p)
			}
		}
	}

	// Corrupt / incomplete plugin directories.
	badDir := t.TempDir()
	writeFile(t, filepath.Join(badDir, "corrupt", "plugin.json"), "{not valid json")
	writeFile(t, filepath.Join(badDir, "nocmd", "plugin.json"), `{"id":"nocmd","name":"No Command","actions":["run"]}`)
	writeFile(t, filepath.Join(badDir, "missingbin", "plugin.json"),
		`{"id":"missingbin","name":"Missing Binary","runtime":"binary","command":["logos-no-such-binary-xyz"],"actions":["run"]}`)
	if err := os.MkdirAll(filepath.Join(badDir, "emptydir"), 0o755); err != nil {
		t.Fatal(err)
	}
	bh := NewHost(badDir)
	blist := bh.List()
	if len(blist) != 2 {
		t.Fatalf("bad dir list len = %d, want 2 (corrupt/missing manifest skipped): %+v", len(blist), blist)
	}
	if blist[0].ID != "missingbin" || blist[1].ID != "nocmd" {
		t.Fatalf("bad dir ids = %q, %q", blist[0].ID, blist[1].ID)
	}
	for _, p := range blist {
		if p.Status != "error" {
			t.Fatalf("%s status = %q, want error", p.ID, p.Status)
		}
		if p.Builtin {
			t.Fatalf("%s should not be builtin", p.ID)
		}
	}
	for _, id := range []string{"missingbin", "nocmd"} {
		res, err := bh.Invoke(ctx, id, "run", nil)
		if err == nil {
			t.Fatalf("Invoke(%s) on broken plugin should fail", id)
		}
		if res.OK || res.Error == "" {
			t.Fatalf("Invoke(%s) result = %+v", id, res)
		}
	}
}

func TestInvokeProcessFailures(t *testing.T) {
	requirePython(t)
	dir := t.TempDir()
	script := `import sys, json
line = sys.stdin.buffer.readline().decode("utf-8")
req = json.loads(line)
action = req["params"]["action"]
if action == "crash":
    sys.stderr.write("boom stderr detail\n")
    sys.exit(3)
if action == "badout":
    sys.stdout.write("not json at all\n")
if action == "rpcerr":
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": 1, "error": {"code": -32000, "message": "rpc exploded"}}) + "\n")
if action == "okfalse":
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": 1, "result": {"ok": False, "error": "logical fail"}}) + "\n")
`
	writeFile(t, filepath.Join(dir, "fakeproc", "main.py"), script)
	writeFile(t, filepath.Join(dir, "fakeproc", "plugin.json"),
		`{"id":"fakeproc","name":"Fake Proc","runtime":"python","command":["python","main.py"],"actions":["crash","badout","rpcerr","okfalse"]}`)

	h := NewHost(dir)
	ctx := context.Background()

	res, err := h.Invoke(ctx, "fakeproc", "crash", nil)
	if err == nil {
		t.Fatal("nonzero exit should return an error")
	}
	if res.OK || !strings.Contains(res.Error, "boom stderr detail") {
		t.Fatalf("crash result = %+v", res)
	}
	if !strings.Contains(err.Error(), "boom stderr detail") {
		t.Fatalf("crash error = %v, want stderr snippet", err)
	}

	res, err = h.Invoke(ctx, "fakeproc", "badout", nil)
	if err == nil {
		t.Fatal("invalid stdout should return an error")
	}
	if res.OK || !strings.Contains(res.Error, "invalid output") {
		t.Fatalf("badout result = %+v", res)
	}

	res, err = h.Invoke(ctx, "fakeproc", "rpcerr", nil)
	if err != nil {
		t.Fatalf("JSON-RPC error response should not be a transport error: %v", err)
	}
	if res.OK || res.Error != "rpc exploded" {
		t.Fatalf("rpcerr result = %+v", res)
	}

	res, err = h.Invoke(ctx, "fakeproc", "okfalse", nil)
	if err != nil {
		t.Fatalf("ok:false result should not be a transport error: %v", err)
	}
	if res.OK || res.Error != "logical fail" {
		t.Fatalf("okfalse result = %+v", res)
	}

	// Canceled context surfaces as an error.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.Invoke(cctx, "fakeproc", "crash", nil); err == nil {
		t.Fatal("canceled context should fail")
	}
}
