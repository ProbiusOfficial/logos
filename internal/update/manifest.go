package update

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	// ManifestSchema is the only manifest schema this client understands.
	ManifestSchema = 1
	// MaxManifestBytes caps the remote manifest size.
	MaxManifestBytes = 1 << 20
)

// Manifest is the release channel document published alongside the binaries.
type Manifest struct {
	Schema    int                `json:"schema"`
	Generated string             `json:"generated"`
	Channels  map[string]Channel `json:"channels"`
}

// Channel describes the current release for one GOOS-GOARCH pair.
type Channel struct {
	App App `json:"app"`
}

// App is the main executable release node.
type App struct {
	Version string  `json:"version"`
	Asset   string  `json:"asset"`
	Size    int64   `json:"size"`
	SHA256  string  `json:"sha256"`
	Patches []Patch `json:"patches"`
}

// Patch is an incremental BSDIFF40 patch from one previous version.
type Patch struct {
	From   string `json:"from"`
	Asset  string `json:"asset"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// ChannelKey maps a GOOS/GOARCH pair to its manifest channel.
func ChannelKey(goos, goarch string) string {
	return strings.ToLower(strings.TrimSpace(goos)) + "-" + strings.ToLower(strings.TrimSpace(goarch))
}

// ValidAssetName rejects paths and control characters in release asset names.
func ValidAssetName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || name != strings.TrimSpace(name) {
		return false
	}
	if strings.ContainsAny(name, "/\\\x00") {
		return false
	}
	return true
}

func validSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// ParseManifest decodes and validates a release manifest.
func ParseManifest(data []byte) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("manifest 解析失败：%w", err)
	}
	if m.Schema != ManifestSchema {
		return nil, fmt.Errorf("manifest schema 不受支持（需要 %d，实际 %d）", ManifestSchema, m.Schema)
	}
	if len(m.Channels) == 0 {
		return nil, errors.New("manifest 缺少 channels")
	}
	for key, ch := range m.Channels {
		if strings.TrimSpace(key) == "" {
			return nil, errors.New("manifest 存在空的 channel 名称")
		}
		app := ch.App
		if strings.TrimSpace(app.Version) == "" {
			return nil, fmt.Errorf("channel %s 缺少 app.version", key)
		}
		if !ValidAssetName(app.Asset) {
			return nil, fmt.Errorf("channel %s 的 app.asset 非法：%q", key, app.Asset)
		}
		if app.Size < 0 {
			return nil, fmt.Errorf("channel %s 的 app.size 非法", key)
		}
		if !validSHA256(strings.ToLower(app.SHA256)) {
			return nil, fmt.Errorf("channel %s 的 app.sha256 非法", key)
		}
		seenFrom := map[string]bool{}
		for i, p := range app.Patches {
			if strings.TrimSpace(p.From) == "" || BaseVersion(p.From) == BaseVersion(app.Version) {
				return nil, fmt.Errorf("channel %s 的 patches[%d].from 非法：%q", key, i, p.From)
			}
			if !ValidAssetName(p.Asset) {
				return nil, fmt.Errorf("channel %s 的 patches[%d].asset 非法：%q", key, i, p.Asset)
			}
			if p.Size < 0 {
				return nil, fmt.Errorf("channel %s 的 patches[%d].size 非法", key, i)
			}
			if !validSHA256(strings.ToLower(p.SHA256)) {
				return nil, fmt.Errorf("channel %s 的 patches[%d].sha256 非法", key, i)
			}
			from := BaseVersion(p.From)
			if seenFrom[from] {
				return nil, fmt.Errorf("channel %s 存在重复的 from=%s 补丁", key, p.From)
			}
			seenFrom[from] = true
		}
	}
	return &m, nil
}

// ChannelFor returns the release node for the given platform.
func (m *Manifest) ChannelFor(goos, goarch string) (Channel, string, error) {
	key := ChannelKey(goos, goarch)
	ch, ok := m.Channels[key]
	if !ok {
		return Channel{}, key, fmt.Errorf("当前发布清单没有 %s 通道", key)
	}
	return ch, key, nil
}

// PatchFor selects the incremental patch matching the running version.
func (a App) PatchFor(version string) (Patch, bool) {
	target := BaseVersion(version)
	for _, p := range a.Patches {
		if BaseVersion(p.From) == target {
			return p, true
		}
	}
	return Patch{}, false
}
