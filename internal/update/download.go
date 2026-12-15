package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"logos/internal/model"
)

const (
	fetchBuffer   = 1 << 20
	fetchIdleTime = 2 * time.Minute
)

// ProgressFunc receives download progress (0..100) and byte counters.
type ProgressFunc func(pct int, read, total int64)

// Client talks to a Logos release manifest and its assets.
type Client struct {
	ManifestURL string
	MirrorURLs  []string
	UserAgent   string
	Tries       int
}

// NewClient builds a release client. mirrorURLs are optional base URLs
// (e.g. https://mirror.example/logos) tried after the manifest directory.
func NewClient(manifestURL, userAgent string, mirrorURLs []string) *Client {
	var mirrors []string
	for _, m := range mirrorURLs {
		m = strings.TrimSpace(m)
		if m != "" {
			mirrors = append(mirrors, strings.TrimRight(m, "/"))
		}
	}
	return &Client{
		ManifestURL: strings.TrimSpace(manifestURL),
		MirrorURLs:  mirrors,
		UserAgent:   userAgent,
		Tries:       3,
	}
}

func newHTTPClient() *http.Client {
	tr, ok := http.DefaultTransport.(*http.Transport)
	if ok {
		tr = tr.Clone()
	} else {
		tr = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	tr.Proxy = http.ProxyFromEnvironment
	tr.ResponseHeaderTimeout = 30 * time.Second
	tr.TLSHandshakeTimeout = 15 * time.Second
	tr.IdleConnTimeout = 90 * time.Second
	return &http.Client{
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("下载重定向次数过多")
			}
			if len(via) > 0 && via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
				return errors.New("下载被重定向到明文 HTTP，已拒绝")
			}
			return nil
		},
	}
}

// AssetURL returns the asset URL next to the manifest URL.
func (c *Client) AssetURL(asset string) string {
	if i := strings.LastIndex(c.ManifestURL, "/"); i > 0 {
		return c.ManifestURL[:i+1] + asset
	}
	return asset
}

func (c *Client) assetURLs(asset string) []string {
	primary := c.AssetURL(asset)
	urls := []string{primary}
	for _, m := range c.MirrorURLs {
		u := m + "/" + asset
		if u != primary {
			urls = append(urls, u)
		}
	}
	return urls
}

// FetchManifest downloads and validates the release manifest.
func (c *Client) FetchManifest() (*Manifest, error) {
	if c.ManifestURL == "" {
		return nil, errors.New("更新地址为空")
	}
	if _, err := url.ParseRequestURI(c.ManifestURL); err != nil {
		return nil, fmt.Errorf("更新地址无效：%w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.ManifestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := newHTTPClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("无法连接更新服务器：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("更新服务器返回 %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxManifestBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > MaxManifestBytes {
		return nil, errors.New("manifest 体积超过限制")
	}
	return ParseManifest(body)
}

// Check fetches the manifest and compares it with the running version.
func (c *Client) Check(current, goos, goarch, installDir string) (model.UpdateStatus, error) {
	m, err := c.FetchManifest()
	if err != nil {
		return model.UpdateStatus{Current: current, UpdateMode: "unsupported"}, err
	}
	return CheckManifest(m, current, goos, goarch, installDir)
}

// CheckManifest evaluates a manifest against the running version.
func CheckManifest(m *Manifest, current, goos, goarch, installDir string) (model.UpdateStatus, error) {
	st := model.UpdateStatus{
		Current:    current,
		Channel:    ChannelKey(goos, goarch),
		UpdateMode: "unsupported",
	}
	if m == nil {
		return st, errors.New("缺少发布清单")
	}
	ch, key, err := m.ChannelFor(goos, goarch)
	if err != nil {
		return st, err
	}
	st.Channel = key
	app := ch.App
	st.Latest = app.Version
	st.Published = m.Generated
	st.FullSize = app.Size
	st.UpdateMode = "in-place"
	st.CanAutoUpdate = dirWritable(installDir)

	switch cmp := CompareVersions(app.Version, current); {
	case cmp < 0:
		st.Note = "远端版本比本机旧，已忽略"
		return st, nil
	case cmp == 0:
		st.Note = "已是最新版本"
		return st, nil
	}

	st.HasUpdate = true
	if p, ok := app.PatchFor(current); ok {
		st.PatchAsset = p.Asset
		st.DownloadSize = p.Size
	} else {
		st.DownloadSize = app.Size
	}
	switch {
	case !st.CanAutoUpdate:
		st.Note = "发现新版本 " + app.Version + "，但安装目录不可写，无法自动替换主程序"
	case st.PatchAsset != "":
		st.Note = "发现新版本 " + app.Version + "（差分补丁，可增量更新）"
	default:
		st.Note = "发现新版本 " + app.Version + "（完整程序）"
	}
	return st, nil
}

func dirWritable(dir string) bool {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return false
	}
	f, err := os.CreateTemp(dir, ".logos-write-test-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

// FileSHA256 hashes a file with streaming I/O.
func FileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.CopyBuffer(h, f, make([]byte, fetchBuffer)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func verifyFile(path, wantSHA string, wantSize int64) error {
	if wantSize > 0 {
		st, err := os.Stat(path)
		if err != nil {
			return err
		}
		if st.Size() != wantSize {
			return fmt.Errorf("体积不符（期望 %d，实际 %d）", wantSize, st.Size())
		}
	}
	got, err := FileSHA256(path)
	if err != nil {
		return err
	}
	if !strings.EqualFold(got, wantSHA) {
		return fmt.Errorf("SHA-256 校验失败（期望 %s…，实际 %s…）", shortSHA(wantSHA), shortSHA(got))
	}
	return nil
}

func shortSHA(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

// Download fetches an asset with resume support, mirrors and SHA-256 verification.
func (c *Client) Download(asset, dst, wantSHA string, wantSize int64, progress ProgressFunc) error {
	if !ValidAssetName(asset) {
		return fmt.Errorf("非法资产名：%q", asset)
	}
	if !validSHA256(strings.ToLower(wantSHA)) {
		return errors.New("缺少有效的 SHA-256 校验值")
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	var lastErr error
	for _, u := range c.assetURLs(asset) {
		if err := c.downloadResume(u, dst, wantSize, progress); err != nil {
			lastErr = err
			continue
		}
		if err := verifyFile(dst, wantSHA, wantSize); err == nil {
			return nil
		} else {
			lastErr = fmt.Errorf("%s 校验失败：%w", asset, err)
		}
		_ = os.Remove(dst)
		_ = os.Remove(dst + ".part")
	}
	if lastErr == nil {
		lastErr = errors.New("没有可用的下载源")
	}
	return lastErr
}

func (c *Client) downloadResume(rawURL, dst string, expectSize int64, progress ProgressFunc) error {
	part := dst + ".part"
	tries := c.Tries
	if tries <= 0 {
		tries = 1
	}
	var lastErr error
	for attempt := 0; attempt < tries; attempt++ {
		lastErr = c.downloadOnce(rawURL, part, expectSize, progress)
		if lastErr == nil {
			return os.Rename(part, dst)
		}
		time.Sleep(time.Duration(attempt+1) * 300 * time.Millisecond)
	}
	return lastErr
}

type idleReader struct {
	r    io.Reader
	last *int64
}

func (i *idleReader) Read(p []byte) (int, error) {
	n, err := i.r.Read(p)
	if n > 0 {
		atomic.StoreInt64(i.last, time.Now().UnixNano())
	}
	return n, err
}

type progressWriter struct {
	dst   io.Writer
	read  int64
	total int64
	last  int
	fn    ProgressFunc
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.dst.Write(b)
	p.read += int64(n)
	if p.total > 0 && p.fn != nil {
		pct := int(p.read * 100 / p.total)
		if pct > 100 {
			pct = 100
		}
		if pct != p.last {
			p.last = pct
			p.fn(pct, p.read, p.total)
		}
	}
	return n, err
}

func (c *Client) downloadOnce(rawURL, part string, expectSize int64, progress ProgressFunc) error {
	var offset int64
	if st, err := os.Stat(part); err == nil {
		offset = st.Size()
	}
	if expectSize > 0 {
		if offset == expectSize {
			return nil
		}
		if offset > expectSize {
			offset = 0
			_ = os.Remove(part)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}

	var lastRead int64
	atomic.StoreInt64(&lastRead, time.Now().UnixNano())
	stopWatch := make(chan struct{})
	defer close(stopWatch)
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stopWatch:
				return
			case <-t.C:
				if time.Since(time.Unix(0, atomic.LoadInt64(&lastRead))) > fetchIdleTime {
					cancel()
					return
				}
			}
		}
	}()

	resp, err := newHTTPClient().Do(req)
	if err != nil {
		return fmt.Errorf("连接下载源失败：%w", err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusPartialContent:
	case http.StatusOK:
		offset = 0
	case http.StatusRequestedRangeNotSatisfiable:
		_ = os.Remove(part)
		return errors.New("服务端拒绝续传，已清空重试")
	default:
		return fmt.Errorf("下载返回 %d", resp.StatusCode)
	}

	flags := os.O_CREATE | os.O_WRONLY
	if offset > 0 {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return err
	}

	total := expectSize
	if total <= 0 && resp.ContentLength > 0 {
		total = offset + resp.ContentLength
	}
	writer := &progressWriter{dst: f, read: offset, total: total, last: -1, fn: progress}
	if progress != nil && total > offset {
		progress(int(offset*100/total), offset, total)
	}
	_, copyErr := io.CopyBuffer(writer, &idleReader{r: resp.Body, last: &lastRead}, make([]byte, fetchBuffer))
	syncErr := f.Sync()
	closeErr := f.Close()
	if copyErr != nil {
		// Keep the partial file for the next resume attempt.
		return copyErr
	}
	if syncErr != nil {
		return syncErr
	}
	if closeErr != nil {
		return closeErr
	}
	if progress != nil && total > 0 {
		progress(100, total, total)
	}
	return nil
}
