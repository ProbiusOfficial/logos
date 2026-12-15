package api

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"

	"logos/internal/model"
	"logos/internal/update"
)

const (
	// defaultUpdateManifestURL points at the latest GitHub Release manifest.
	defaultUpdateManifestURL = "https://github.com/ProbiusOfficial/logos/releases/latest/download/manifest.json"
	// releasePageURL is shown in the UI as the manual fallback.
	releasePageURL = "https://github.com/ProbiusOfficial/logos/releases/latest"
)

func updateManifestURL() string {
	if v := strings.TrimSpace(os.Getenv("LOGOS_UPDATE_URL")); v != "" {
		return v
	}
	return defaultUpdateManifestURL
}

func updateMirrors() []string {
	raw := strings.TrimSpace(os.Getenv("LOGOS_UPDATE_MIRROR"))
	if raw == "" {
		return nil
	}
	var out []string
	for _, item := range strings.Split(raw, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func (c *Core) updateClient() *update.Client {
	return update.NewClient(updateManifestURL(), "logos/"+c.version, updateMirrors())
}

func (c *Core) executablePath() (string, error) {
	if c.updateExe != nil {
		return c.updateExe()
	}
	return os.Executable()
}

func (c *Core) updateInstallDir() string {
	exe, err := c.executablePath()
	if err != nil || strings.TrimSpace(exe) == "" {
		return c.dataDir
	}
	return filepath.Dir(exe)
}

func (c *Core) emitUpdate(phase string, pct int, msg string) {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	c.emit("update", phase, msg, phase != "error", map[string]any{
		"phase": phase,
		"pct":   pct,
	})
}

// CheckUpdate queries the release manifest and compares it with the running
// version. It honors the persisted offline switch (no network request).
func (c *Core) CheckUpdate() model.UpdateStatus {
	st := model.UpdateStatus{Current: c.version, UpdateMode: "unsupported"}
	if c.GetSettings().Offline {
		st.Note = "离线模式已开启，已跳过联网检查更新"
		return st
	}
	res, err := c.updateClient().Check(c.version, goruntime.GOOS, goruntime.GOARCH, c.updateInstallDir())
	if err != nil {
		res.Current = c.version
		if res.UpdateMode == "" {
			res.UpdateMode = "unsupported"
		}
		res.Note = err.Error()
		return res
	}
	return res
}

// ApplyUpdate downloads the selected increment (BSDIFF patch preferred, full
// executable as fallback), verifies its SHA-256, swaps the running executable
// and relaunches the new version.
func (c *Core) ApplyUpdate() error {
	c.updateMu.Lock()
	if c.updating {
		c.updateMu.Unlock()
		return errors.New("更新已在进行中")
	}
	c.updating = true
	c.updateMu.Unlock()
	defer func() {
		c.updateMu.Lock()
		c.updating = false
		c.updateMu.Unlock()
	}()

	if c.GetSettings().Offline {
		return errors.New("离线模式已开启，无法联网更新")
	}
	fail := func(err error) error {
		c.emitUpdate("error", 0, err.Error())
		c.auditEvent("system", "update", "", "更新失败："+err.Error(), false, nil)
		return err
	}

	client := c.updateClient()
	m, err := client.FetchManifest()
	if err != nil {
		return fail(err)
	}
	dir := c.updateInstallDir()
	st, err := update.CheckManifest(m, c.version, goruntime.GOOS, goruntime.GOARCH, dir)
	if err != nil {
		return fail(err)
	}
	if !st.HasUpdate {
		if st.Note != "" {
			return errors.New(st.Note)
		}
		return errors.New("已是最新版本")
	}
	if !st.CanAutoUpdate {
		return fail(errors.New("安装目录不可写，无法自动替换主程序"))
	}
	exe, err := c.executablePath()
	if err != nil {
		return fail(fmt.Errorf("无法定位当前程序：%w", err))
	}

	kind := "完整程序"
	if st.PatchAsset != "" {
		kind = "增量补丁"
	}
	c.auditEvent("system", "update", "", fmt.Sprintf("开始更新 %s → %s（%s）", c.version, st.Latest, kind), true, nil)
	c.emitUpdate("start", 0, fmt.Sprintf("准备更新到 %s（%s）", st.Latest, kind))

	staging := filepath.Join(os.TempDir(), fmt.Sprintf("logos-update-%d", os.Getpid()))
	_ = os.RemoveAll(staging)
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return fail(err)
	}
	defer os.RemoveAll(staging)

	next, err := client.Stage(m, st, exe, staging, c.emitUpdate)
	if err != nil {
		return fail(err)
	}

	c.emitUpdate("install", 95, "替换主程序")
	if err := update.ReplaceExe(exe, next); err != nil {
		return fail(err)
	}
	_ = os.RemoveAll(staging)
	c.auditEvent("system", "update", "", "已更新到 "+st.Latest, true, nil)
	c.emitUpdate("restart", 100, "更新完成，正在重启")

	args := append([]string{}, os.Args[1:]...)
	args = append(args, fmt.Sprintf("--after-update=%d", os.Getpid()))
	relaunch := c.updateRelaunch
	if relaunch == nil {
		relaunch = update.Relaunch
	}
	if err := relaunch(exe, args, filepath.Dir(exe)); err != nil {
		c.emitUpdate("error", 100, "新版本已就位，但自动重启失败，请手动打开："+exe)
		return fmt.Errorf("新版本已就位，但自动重启失败：%w", err)
	}
	exit := c.updateExit
	if exit == nil {
		exit = os.Exit
	}
	exit(0)
	return nil
}
