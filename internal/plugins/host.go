// Package plugins implements the isolated plugin host: it discovers plugins
// under a data directory, persists enable/disable state and invokes plugin
// actions over a line-delimited JSON-RPC stdio protocol.
package plugins

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"logos/internal/model"
)

//go:embed samples/*
var sampleFS embed.FS

const (
	stateFileName    = ".state.json"
	defaultTimeout   = 10 * time.Second
	maxOutputBytes   = 4 << 20
	maxStderrBytes   = 8 << 10
	maxStderrInError = 400
)

// builtinSampleIDs are the bundled sample plugins written by InstallSamples.
var builtinSampleIDs = map[string]bool{
	"flag-collector": true,
	"report-export":  true,
}

type manifest struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Description  string   `json:"description"`
	Runtime      string   `json:"runtime"`
	Command      []string `json:"command"`
	Actions      []string `json:"actions"`
	Capabilities []string `json:"capabilities"`
	Builtin      bool     `json:"builtin,omitempty"`
}

type pluginEntry struct {
	dir  string
	info model.PluginInfo
	mf   manifest
}

// Host discovers and runs plugins under a data directory.
type Host struct {
	dir string
	mu  sync.Mutex
}

// NewHost creates a plugin host rooted at dir.
func NewHost(dir string) *Host { return &Host{dir: dir} }

// InstallSamples writes bundled sample plugins when they do not exist yet.
// Existing files are never overwritten so user edits survive upgrades.
func (h *Host) InstallSamples() error {
	if strings.TrimSpace(h.dir) == "" {
		return errors.New("plugins: empty plugin directory")
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	if err := os.MkdirAll(h.dir, 0o755); err != nil {
		return fmt.Errorf("plugins: create dir: %w", err)
	}
	err := fs.WalkDir(sampleFS, "samples", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel := strings.TrimPrefix(path, "samples/")
		target := filepath.Join(h.dir, filepath.FromSlash(rel))
		if _, statErr := os.Stat(target); statErr == nil {
			return nil // already installed: keep user copy
		}
		data, readErr := sampleFS.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		return fmt.Errorf("plugins: install samples: %w", err)
	}
	return nil
}

// List returns discovered plugins sorted by ID. Invalid manifests are skipped.
func (h *Host) List() []model.PluginInfo {
	entries := h.discover()
	out := make([]model.PluginInfo, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// SetEnabled toggles a plugin and persists the state file.
func (h *Host) SetEnabled(id string, enabled bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	found := false
	for _, e := range h.discoverLocked() {
		if e.info.ID == id {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("plugins: plugin %q not found", id)
	}
	if err := os.MkdirAll(h.dir, 0o755); err != nil {
		return fmt.Errorf("plugins: create dir: %w", err)
	}
	state := h.readStateLocked()
	state[id] = enabled
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.WriteFile(h.statePath(), data, 0o644); err != nil {
		return fmt.Errorf("plugins: write state: %w", err)
	}
	return nil
}

// Invoke runs one plugin action over the JSON-RPC stdio protocol.
func (h *Host) Invoke(ctx context.Context, id, action string, params map[string]any) (model.PluginResult, error) {
	entry, err := h.lookup(id)
	if err != nil {
		return model.PluginResult{OK: false, Error: err.Error()}, err
	}
	if !entry.info.Enabled || entry.info.Status == "disabled" {
		err := fmt.Errorf("plugins: plugin %q is disabled", id)
		return model.PluginResult{OK: false, Error: err.Error()}, err
	}
	if entry.info.Status == "error" || len(entry.mf.Command) == 0 {
		err := fmt.Errorf("plugins: plugin %q is not runnable (manifest error)", id)
		return model.PluginResult{OK: false, Error: err.Error()}, err
	}
	allowed := false
	for _, a := range entry.mf.Actions {
		if a == action {
			allowed = true
			break
		}
	}
	if !allowed {
		err := fmt.Errorf("plugins: plugin %q does not support action %q", id, action)
		return model.PluginResult{OK: false, Error: err.Error()}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	if params == nil {
		params = map[string]any{}
	}
	request := rpcRequest{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "invoke",
		Params: rpcRequestParams{
			Action: action,
			Params: params,
		},
	}
	payload, err := json.Marshal(request)
	if err != nil {
		return model.PluginResult{OK: false, Error: err.Error()}, fmt.Errorf("plugins: encode request: %w", err)
	}
	payload = append(payload, '\n')

	argv := append([]string(nil), entry.mf.Command...)
	argv[0] = resolveCommand(entry.dir, argv[0])

	runCtx, cancel := context.WithTimeout(ctx, defaultTimeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	cmd.Dir = entry.dir
	cmd.Stdin = bytes.NewReader(payload)
	stdout := &limitBuffer{max: maxOutputBytes}
	stderr := &limitBuffer{max: maxStderrBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Env = append(os.Environ(), "PYTHONIOENCODING=utf-8")

	runErr := cmd.Run()
	stderrText := strings.TrimSpace(string(stderr.buf))

	if runCtx.Err() != nil {
		var msg string
		switch {
		case ctx.Err() != nil:
			msg = fmt.Sprintf("plugin %s canceled: %v", id, ctx.Err())
		default:
			msg = fmt.Sprintf("plugin %s timed out after %s", id, defaultTimeout)
		}
		if stderrText != "" {
			msg += ": " + snippet(stderrText, maxStderrInError)
		}
		return model.PluginResult{OK: false, Error: msg}, errors.New(msg)
	}
	if runErr != nil {
		msg := fmt.Sprintf("plugin %s failed: %v", id, runErr)
		if stderrText != "" {
			msg += ": " + snippet(stderrText, maxStderrInError)
		}
		return model.PluginResult{OK: false, Error: msg}, errors.New(msg)
	}

	resp, perr := parseRPCResponse(stdout.buf)
	if perr != nil {
		msg := fmt.Sprintf("plugin %s returned invalid output: %v", id, perr)
		if stderrText != "" {
			msg += ": " + snippet(stderrText, maxStderrInError)
		}
		if out := snippet(strings.TrimSpace(string(stdout.buf)), 200); out != "" {
			msg += fmt.Sprintf(" (stdout: %q)", out)
		}
		return model.PluginResult{OK: false, Error: msg}, errors.New(msg)
	}
	if resp.Error != nil {
		msg := strings.TrimSpace(resp.Error.Message)
		if msg == "" {
			msg = fmt.Sprintf("plugin %s returned JSON-RPC error %d", id, resp.Error.Code)
		}
		return model.PluginResult{OK: false, Error: msg}, nil
	}
	if resp.Result == nil {
		msg := fmt.Sprintf("plugin %s returned an empty result", id)
		return model.PluginResult{OK: false, Error: msg}, errors.New(msg)
	}
	out := model.PluginResult{
		OK:     resp.Result.OK,
		Output: resp.Result.Output,
		Data:   resp.Result.Data,
		Error:  resp.Result.Error,
	}
	if !out.OK && out.Error == "" {
		out.Error = "plugin reported failure"
	}
	return out, nil
}

// Close releases plugin host resources.
func (h *Host) Close() error { return nil }

// ---- discovery / state -----------------------------------------------------

func (h *Host) statePath() string {
	return filepath.Join(h.dir, stateFileName)
}

func (h *Host) readStateLocked() map[string]bool {
	state := map[string]bool{}
	data, err := os.ReadFile(h.statePath())
	if err != nil {
		return state
	}
	var parsed map[string]bool
	if err := json.Unmarshal(data, &parsed); err != nil || parsed == nil {
		return state
	}
	return parsed
}

func (h *Host) lookup(id string) (pluginEntry, error) {
	for _, e := range h.discover() {
		if e.info.ID == id {
			return e, nil
		}
	}
	return pluginEntry{}, fmt.Errorf("plugins: plugin %q not found", id)
}

func (h *Host) discover() []pluginEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.discoverLocked()
}

func (h *Host) discoverLocked() []pluginEntry {
	if strings.TrimSpace(h.dir) == "" {
		return nil
	}
	dirents, err := os.ReadDir(h.dir)
	if err != nil {
		return nil
	}
	state := h.readStateLocked()
	var out []pluginEntry
	seen := map[string]bool{}
	for _, de := range dirents {
		if !de.IsDir() {
			continue
		}
		name := de.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		pdir := filepath.Join(h.dir, name)
		data, err := os.ReadFile(filepath.Join(pdir, "plugin.json"))
		if err != nil {
			continue
		}
		var mf manifest
		if err := json.Unmarshal(data, &mf); err != nil {
			continue // ignore corrupt manifest
		}
		id := strings.TrimSpace(mf.ID)
		if id == "" {
			id = name
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true

		enabled, ok := state[id]
		if !ok {
			enabled = true // default enabled
		}

		actionList := make([]string, len(mf.Actions))
		copy(actionList, mf.Actions)
		if actionList == nil {
			actionList = []string{}
		}

		status := "ready"
		switch {
		case !enabled:
			status = "disabled"
		case len(mf.Command) == 0 || strings.TrimSpace(mf.Command[0]) == "":
			status = "error"
		default:
			if err := checkCommand(pdir, mf.Command[0]); err != nil {
				status = "error"
			}
		}

		nameOut := strings.TrimSpace(mf.Name)
		if nameOut == "" {
			nameOut = id
		}
		caps := make([]string, len(mf.Capabilities))
		copy(caps, mf.Capabilities)
		if len(caps) == 0 {
			caps = nil
		}

		info := model.PluginInfo{
			ID:           id,
			Name:         nameOut,
			Version:      mf.Version,
			Description:  mf.Description,
			Runtime:      mf.Runtime,
			Enabled:      enabled,
			Status:       status,
			Path:         pdir,
			Builtin:      mf.Builtin || builtinSampleIDs[id],
			Actions:      actionList,
			Capabilities: caps,
		}
		out = append(out, pluginEntry{dir: pdir, info: info, mf: mf})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].info.ID < out[j].info.ID })
	return out
}

// resolveCommand resolves a relative command[0] against the plugin directory.
func resolveCommand(pluginDir, cmd0 string) string {
	if cmd0 == "" || filepath.IsAbs(cmd0) {
		return cmd0
	}
	if strings.ContainsAny(cmd0, `/\`) {
		return filepath.Join(pluginDir, cmd0)
	}
	candidate := filepath.Join(pluginDir, cmd0)
	if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
		return candidate
	}
	return cmd0 // resolved through PATH
}

// checkCommand returns an error when command[0] cannot be located.
func checkCommand(pluginDir, cmd0 string) error {
	resolved := resolveCommand(pluginDir, cmd0)
	if filepath.IsAbs(resolved) || strings.ContainsAny(resolved, `/\`) {
		st, err := os.Stat(resolved)
		if err != nil {
			return fmt.Errorf("command not found: %s", cmd0)
		}
		if st.IsDir() {
			return fmt.Errorf("command is a directory: %s", cmd0)
		}
		return nil
	}
	if _, err := exec.LookPath(resolved); err != nil {
		return fmt.Errorf("command not found in PATH: %s", cmd0)
	}
	return nil
}

// ---- JSON-RPC stdio protocol ------------------------------------------------

type rpcRequestParams struct {
	Action string         `json:"action"`
	Params map[string]any `json:"params"`
}

type rpcRequest struct {
	JSONRPC string           `json:"jsonrpc"`
	ID      int              `json:"id"`
	Method  string           `json:"method"`
	Params  rpcRequestParams `json:"params"`
}

type rpcResult struct {
	OK     bool           `json:"ok"`
	Output string         `json:"output"`
	Data   map[string]any `json:"data"`
	Error  string         `json:"error"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  *rpcResult      `json:"result"`
	Error   *rpcError       `json:"error"`
}

// parseRPCResponse finds the first stdout line that is a JSON-RPC response.
func parseRPCResponse(out []byte) (*rpcResponse, error) {
	text := strings.TrimPrefix(string(out), "\ufeff")
	var lastErr error
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var resp rpcResponse
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			lastErr = err
			continue
		}
		if resp.Result == nil && resp.Error == nil {
			lastErr = errors.New("missing result/error field")
			continue
		}
		return &resp, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, errors.New("no response line on stdout")
}

// limitBuffer keeps at most max bytes and silently discards the rest so a
// chatty plugin can never block on a full pipe or exhaust memory.
type limitBuffer struct {
	buf []byte
	max int
}

func (b *limitBuffer) Write(p []byte) (int, error) {
	if len(b.buf) < b.max {
		remain := b.max - len(b.buf)
		if remain > len(p) {
			remain = len(p)
		}
		b.buf = append(b.buf, p[:remain]...)
	}
	return len(p), nil
}

func snippet(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
