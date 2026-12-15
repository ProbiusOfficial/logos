package update

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"logos/internal/model"
)

// PhaseFunc reports update phases ("download", "verify", "install", ...).
type PhaseFunc func(phase string, pct int, msg string)

// Stage prepares a verified next executable in stagingDir. It prefers the
// incremental BSDIFF40 patch and falls back to the full asset when the patch
// is unavailable, fails to download or does not reconstruct the expected hash.
func (c *Client) Stage(m *Manifest, st model.UpdateStatus, currentExe, stagingDir string, progress PhaseFunc) (string, error) {
	if m == nil {
		return "", errors.New("缺少发布清单")
	}
	ch, ok := m.Channels[st.Channel]
	if !ok {
		return "", fmt.Errorf("发布清单缺少通道 %s", st.Channel)
	}
	app := ch.App
	if err := os.MkdirAll(stagingDir, 0o755); err != nil {
		return "", err
	}
	emit := func(phase string, pct int, msg string) {
		if progress != nil {
			progress(phase, pct, msg)
		}
	}

	next := filepath.Join(stagingDir, app.Asset)
	prepared := false

	if st.PatchAsset != "" {
		patch, found := findPatch(app, st.PatchAsset, st.Current)
		if found {
			emit("download", 0, "下载差分补丁（增量）")
			patchPath := filepath.Join(stagingDir, "delta.bsdiff")
			err := c.Download(st.PatchAsset, patchPath, patch.SHA256, patch.Size, func(pct int, _, _ int64) {
				emit("download", pct*85/100, "下载差分补丁（增量）")
			})
			if err == nil {
				if nextBytes, aerr := buildPatched(currentExe, patchPath); aerr == nil {
					sum := sha256.Sum256(nextBytes)
					if strings.EqualFold(hex.EncodeToString(sum[:]), app.SHA256) {
						if werr := os.WriteFile(next, nextBytes, 0o755); werr == nil {
							_ = os.Chmod(next, 0o755)
							prepared = true
						}
					}
				}
			}
			if !prepared {
				emit("download", 0, "差分补丁不可用，改用完整程序")
				_ = os.Remove(next)
			}
		}
	}

	if !prepared {
		emit("download", 0, "下载完整程序")
		if err := c.Download(app.Asset, next, app.SHA256, app.Size, func(pct int, _, _ int64) {
			emit("download", pct*90/100, "下载完整程序")
		}); err != nil {
			return "", err
		}
	}

	emit("verify", 92, "校验新版本")
	if err := verifyFile(next, app.SHA256, app.Size); err != nil {
		return "", err
	}
	return next, nil
}

func findPatch(app App, asset, current string) (Patch, bool) {
	for _, p := range app.Patches {
		if p.Asset == asset && BaseVersion(p.From) == BaseVersion(current) {
			return p, true
		}
	}
	return Patch{}, false
}

func buildPatched(currentExe, patchPath string) ([]byte, error) {
	old, err := os.ReadFile(currentExe)
	if err != nil {
		return nil, err
	}
	patch, err := os.ReadFile(patchPath)
	if err != nil {
		return nil, err
	}
	return ApplyBSDiff(old, patch)
}

// ReplaceExe swaps target with next using a same-directory rename dance so a
// running Windows executable can be updated without truncating in place.
func ReplaceExe(target, next string) error {
	backup := target + ".old"
	tmp := filepath.Join(filepath.Dir(target), filepath.Base(target)+".new")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	_ = os.Remove(tmp)

	hadTarget := false
	if _, err := os.Stat(target); err == nil {
		hadTarget = true
		_ = os.Remove(backup)
		if err := renameWithRetry(target, backup); err != nil {
			return fmt.Errorf("无法替换运行中的程序（%w）", err)
		}
	} else if _, err := os.Stat(backup); err == nil {
		// Previous update was interrupted between the two renames; restore the
		// only remaining copy before retrying.
		if err := renameWithRetry(backup, target); err != nil {
			return fmt.Errorf("安装目录缺少主程序且无法恢复（%w）", err)
		}
		hadTarget = true
		if err := renameWithRetry(target, backup); err != nil {
			return err
		}
	}

	if err := copyFile(next, tmp, 0o755); err != nil {
		_ = os.Remove(tmp)
		if hadTarget {
			_ = os.Rename(backup, target)
		}
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		if hadTarget {
			_ = os.Rename(backup, target)
			return fmt.Errorf("落盘失败，已还原旧版本（%w）", err)
		}
		return err
	}
	return nil
}

func renameWithRetry(src, dst string) error {
	var err error
	for i := 0; i < 20; i++ {
		if err = os.Rename(src, dst); err == nil {
			return nil
		}
		time.Sleep(120 * time.Millisecond)
	}
	return err
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if err := out.Chmod(mode); err != nil {
		_ = out.Close()
		return err
	}
	if _, err := io.CopyBuffer(out, in, make([]byte, fetchBuffer)); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// Relaunch starts the updated executable after the current process exits.
func Relaunch(exe string, args []string, dir string) error {
	cmd := exec.Command(exe, args...)
	if strings.TrimSpace(dir) != "" {
		cmd.Dir = dir
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// CleanupLeftovers removes stale ".new" copies immediately and delays removal
// of the ".old" backup so a freshly started binary has a rollback window.
func CleanupLeftovers(exePath string) {
	if strings.TrimSpace(exePath) == "" {
		return
	}
	_ = os.Remove(exePath + ".new")
	go func() {
		time.Sleep(20 * time.Second)
		_ = os.Remove(exePath + ".old")
	}()
}
