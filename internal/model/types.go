// Package model contains the shared data contracts between the Logos engine,
// the local HTTP/RAW interface and the embedded frontend.
package model

// Version is the application version shown in the UI and /raw health replies.
// Release builds override it via -ldflags "-X logos/internal/model.Version=x.y.z".
var Version = "0.1.0"

// ExtPanelConfig stores the extension sidebar layout per user: component
// order and per-component visibility. Unknown IDs are ignored on load.
type ExtPanelConfig struct {
	Order   []string        `json:"order,omitempty"`
	Enabled map[string]bool `json:"enabled,omitempty"`
}

// DefaultExtPanelConfig returns the default extension panel layout. The quick
// command component is off by default.
func DefaultExtPanelConfig() ExtPanelConfig {
	return ExtPanelConfig{
		Order: []string{"overview", "caps", "stable", "tty", "snippets", "tunnels", "activity"},
		Enabled: map[string]bool{
			"overview": true,
			"caps":     true,
			"stable":   true,
			"tty":      true,
			"snippets": false,
			"tunnels":  true,
			"activity": true,
		},
	}
}

// ExtPanelModuleIDs lists the known extension panel component IDs in default
// order.
func ExtPanelModuleIDs() []string {
	return []string{"overview", "caps", "stable", "tty", "snippets", "tunnels", "activity"}
}

// Settings are the persisted user preferences.
type Settings struct {
	Theme            string         `json:"theme"`            // light | dark
	AIMode           string         `json:"aiMode"`           // visible | silent
	Offline          bool           `json:"offline"`          // no outbound non-target requests
	RawAddr          string         `json:"rawAddr"`          // default 127.0.0.1:9222
	RawEnabled       bool           `json:"rawEnabled"`       // AI takeover switch
	TerminalFontSize int            `json:"terminalFontSize"` // 12..18
	ExtPanel         ExtPanelConfig `json:"extPanel"`
}

// DefaultSettings returns the first-run defaults.
func DefaultSettings() Settings {
	return Settings{
		Theme:            "light",
		AIMode:           "visible",
		Offline:          false,
		RawAddr:          "127.0.0.1:9222",
		RawEnabled:       false,
		TerminalFontSize: 13,
		ExtPanel:         DefaultExtPanelConfig(),
	}
}

// UpdateStatus describes the result of a self-update check.
type UpdateStatus struct {
	Current       string `json:"current"`
	Latest        string `json:"latest"`
	HasUpdate     bool   `json:"hasUpdate"`
	Published     string `json:"published"`
	Channel       string `json:"channel"`
	PatchAsset    string `json:"patchAsset"`
	DownloadSize  int64  `json:"downloadSize"`
	FullSize      int64  `json:"fullSize"`
	UpdateMode    string `json:"updateMode"` // in-place | unsupported
	CanAutoUpdate bool   `json:"canAutoUpdate"`
	Note          string `json:"note"`
}

// RawInfo describes the local AI takeover endpoint. Token is rotated on every
// enable/disable cycle, mirroring the "closing takeover revokes the token" rule.
type RawInfo struct {
	Enabled  bool   `json:"enabled"`
	Endpoint string `json:"endpoint"`
	Token    string `json:"token"`
	Mode     string `json:"mode"` // visible | silent
}

// Bootstrap is returned once when the frontend starts.
type Bootstrap struct {
	Version  string   `json:"version"`
	DataDir  string   `json:"dataDir"`
	Mode     string   `json:"mode"` // desktop | headless
	Settings Settings `json:"settings"`
	Raw      RawInfo  `json:"raw"`
}

// Intent is the optional free-form intent attached to an AI or human action.
// It is recorded in the command block / audit trail but never blocks execution.
type Intent struct {
	Hypothesis string `json:"hypothesis,omitempty"` // 假设
	Expected   string `json:"expected,omitempty"`   // 期望
	Criteria   string `json:"criteria,omitempty"`   // 判据
	Evidence   string `json:"evidence,omitempty"`   // 证据等级
}

// Session is a target connection (a webshell or an accepted reverse shell).
type Session struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	URL          string            `json:"url"`
	Lang         string            `json:"lang"`    // php | jsp | aspx | shell
	Kind         string            `json:"kind"`    // webshell | reverse | bind | listener
	Payload      string            `json:"payload"` // mini_raw | mini_base64 | mini_obf | logos | full | reverse | bind
	Param        string            `json:"param"`
	Password     string            `json:"password"`
	Encode       string            `json:"encode"` // raw | base64 | obf
	Headers      map[string]string `json:"headers,omitempty"`
	Proxy        string            `json:"proxy,omitempty"` // upstream socks5 URL
	Group        string            `json:"group,omitempty"`
	Note         string            `json:"note,omitempty"`
	State        string            `json:"state"` // online | offline | degraded | listening
	Capabilities []string          `json:"capabilities"`
	CreatedAt    int64             `json:"createdAt"`
	UpdatedAt    int64             `json:"updatedAt"`
	Extra        map[string]string `json:"extra,omitempty"` // listener tunnelId, connId, remote addr...
}

// SessionPatch is a partial update of user-editable session metadata. Pointer
// fields distinguish "not supplied" from an empty value.
type SessionPatch struct {
	Name  *string `json:"name,omitempty"`
	Group *string `json:"group,omitempty"`
	Note  *string `json:"note,omitempty"`
}

// UpgradeSessionRequest asks the engine to deploy a richer shell through a
// command-only (cmd_get / cmd_post) session and switch the session to it after
// verification.
type UpgradeSessionRequest struct {
	SessionID string `json:"sessionId"`
	Target    string `json:"target"`              // logos (default) | mini_raw | mini_base64 | mini_obf
	Password  string `json:"password,omitempty"`  // target=logos; generated when empty
	Filename  string `json:"filename,omitempty"`  // empty -> random name
	TargetDir string `json:"targetDir,omitempty"` // optional absolute directory on target
	TargetURL string `json:"targetUrl,omitempty"` // optional URL of the new shell
}

// UpgradeStep records one observable step of a shell upgrade.
type UpgradeStep struct {
	Stage     string `json:"stage"` // probe | env | generate | write | verify | switch | cleanup
	Title     string `json:"title"`
	Detail    string `json:"detail"`
	OK        bool   `json:"ok"`
	LatencyMs int64  `json:"latencyMs,omitempty"`
}

// UpgradeResult is the outcome of UpgradeSession. Operational failures return
// OK=false with the executed steps and a message instead of a Go error so the
// UI can render the full trace and rollback state.
type UpgradeResult struct {
	OK       bool          `json:"ok"`
	Session  Session       `json:"session"`
	FileName string        `json:"fileName,omitempty"`
	URL      string        `json:"url,omitempty"`
	Message  string        `json:"message,omitempty"`
	Steps    []UpgradeStep `json:"steps"`
}

// StabilizeRequest asks the engine to turn a WebShell into a stable reverse or
// bind shell by deploying a tunnel.php-style PHP agent through the command
// channel and starting it with the target PHP CLI.
type StabilizeRequest struct {
	SessionID   string `json:"sessionId"`
	Mode        string `json:"mode"`                  // reverse | bind | http
	Host        string `json:"host,omitempty"`        // reverse: callback host; bind: bind address on target
	Port        int    `json:"port"`                  // reverse callback port / bind listen port
	ConnectHost string `json:"connectHost,omitempty"` // bind: address Logos dials (default: session URL host)
	PublicURL   string `json:"publicUrl,omitempty"`   // http: web URL of deployed agent (default derived from session URL)
	Filename    string `json:"filename,omitempty"`    // empty -> random tunnel_*.php
	TargetDir   string `json:"targetDir,omitempty"`
	TimeoutSec  int    `json:"timeoutSec,omitempty"` // default 12s
	Cols        int    `json:"cols,omitempty"`       // initial PTY columns (default 100)
	Rows        int    `json:"rows,omitempty"`       // initial PTY rows (default 30)
}

// StabilizeResult is the outcome of StabilizeSession. Operational failures
// return OK=false with the executed steps and the source session unchanged.
type StabilizeResult struct {
	OK         bool          `json:"ok"`
	Mode       string        `json:"mode"`
	Session    Session       `json:"session"` // newly created stable shell session
	Source     Session       `json:"source"`  // original webshell session
	TunnelID   string        `json:"tunnelId,omitempty"`
	ScriptPath string        `json:"scriptPath,omitempty"`
	Message    string        `json:"message,omitempty"`
	Steps      []UpgradeStep `json:"steps"`
}

// TTYDetectResult describes interactive TTY capability of a session.
type TTYDetectResult struct {
	OK          bool     `json:"ok"`
	State       string   `json:"state"` // pseudo | semi | tty
	Platform    string   `json:"platform"`
	Term        string   `json:"term,omitempty"`
	Size        string   `json:"size,omitempty"`
	Tools       []string `json:"tools,omitempty"`
	CanFix      bool     `json:"canFix"`
	Recommended string   `json:"recommended,omitempty"`
	Message     string   `json:"message,omitempty"`
}

// TTYFixResult is returned by ApplyTTYFix.
type TTYFixResult struct {
	OK        bool   `json:"ok"`
	State     string `json:"state"`
	Technique string `json:"technique"`
	Detail    string `json:"detail,omitempty"`
	Message   string `json:"message,omitempty"`
}

// DetectRequest asks the backend to identify how a URL executes commands.
type DetectRequest struct {
	URL      string `json:"url"`
	Param    string `json:"param,omitempty"`
	Password string `json:"password,omitempty"`
	Proxy    string `json:"proxy,omitempty"`
	Adapter  string `json:"adapter,omitempty"` // 空或 auto 为自动识别；否则指定协议
	Method   string `json:"method,omitempty"`  // 空或 auto 为自动；GET / POST
}

// DetectAttempt records one probe in the detection chain.
type DetectAttempt struct {
	Stage     string `json:"stage"`            // cmd | eval | aes
	Method    string `json:"method,omitempty"` // GET | POST
	Param     string `json:"param,omitempty"`
	Adapter   string `json:"adapter,omitempty"` // cmd_get / cmd_post / mini_* / logos
	OK        bool   `json:"ok"`
	LatencyMs int64  `json:"latencyMs"`
	Detail    string `json:"detail,omitempty"`
}

// DetectResult is the outcome of auto-detecting a WebShell protocol.
type DetectResult struct {
	OK           bool            `json:"ok"`
	Adapter      string          `json:"adapter,omitempty"`
	Method       string          `json:"method,omitempty"`
	Param        string          `json:"param,omitempty"`
	LatencyMs    int64           `json:"latencyMs"`
	Capabilities []string        `json:"capabilities,omitempty"`
	Message      string          `json:"message,omitempty"`
	Attempts     []DetectAttempt `json:"attempts"`
}

// TestResult is returned by connection / service / tunnel probes.
type TestResult struct {
	OK           bool     `json:"ok"`
	LatencyMs    int64    `json:"latencyMs"`
	Capabilities []string `json:"capabilities,omitempty"`
	Message      string   `json:"message,omitempty"`
}

// ExecResult is one command block.
type ExecResult struct {
	BlockID    string `json:"blockId"`
	Command    string `json:"command"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	ExitCode   int    `json:"exitCode"`
	DurationMs int64  `json:"durationMs"`
}

// FileEntry is one directory listing row.
type FileEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Type    string `json:"type"` // file | dir | link
	Size    int64  `json:"size"`
	Perm    string `json:"perm"`
	ModTime string `json:"modTime"`
}

// FileContent carries file bytes. Base64 is true when Content is base64 text.
type FileContent struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Content string `json:"content"`
	Base64  bool   `json:"base64"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
}

// Tunnel is a socks5 listener, local port forward or reverse-shell listener.
type Tunnel struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Kind        string            `json:"kind"` // socks5 | forward | listen
	SessionID   string            `json:"sessionId"`
	ListenAddr  string            `json:"listenAddr"`
	TargetAddr  string            `json:"targetAddr"`
	Upstream    string            `json:"upstream,omitempty"`
	State       string            `json:"state"` // running | stopped | error
	Connections int               `json:"connections"`
	Error       string            `json:"error,omitempty"`
	CreatedAt   int64             `json:"createdAt"`
	Extra       map[string]string `json:"extra,omitempty"`
}

// TunnelRequest is used by CreateTunnel and PreflightTunnel.
type TunnelRequest struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"` // socks5 | forward | listen
	SessionID  string `json:"sessionId"`
	ListenAddr string `json:"listenAddr"`
	TargetAddr string `json:"targetAddr"`
	Upstream   string `json:"upstream,omitempty"`
}

// ServiceConn is a stored internal-network service connection.
type ServiceConn struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Type      string            `json:"type"` // redis | mysql | ftp | smb | ssh | memcached | mongodb | elasticsearch | generic
	Host      string            `json:"host"`
	Port      int               `json:"port"`
	Auth      string            `json:"auth"` // none | password | key | hash
	Username  string            `json:"username,omitempty"`
	Password  string            `json:"password,omitempty"`
	Key       string            `json:"key,omitempty"`
	Database  string            `json:"database,omitempty"`
	TunnelID  string            `json:"tunnelId,omitempty"`
	State     string            `json:"state"` // unknown | online | offline
	CreatedAt int64             `json:"createdAt"`
	UpdatedAt int64             `json:"updatedAt"`
	Extra     map[string]string `json:"extra,omitempty"`
}

// ServiceResult is returned by CallService / TestService.
type ServiceResult struct {
	OK         bool           `json:"ok"`
	Data       map[string]any `json:"data,omitempty"`
	Message    string         `json:"message,omitempty"`
	DurationMs int64          `json:"durationMs"`
}

// GenRequest is the WebShell generator input. First release supports lang=php.
type GenRequest struct {
	Lang     string `json:"lang"`     // php | jsp | aspx (php implemented first)
	Kind     string `json:"kind"`     // mini | logos | full
	Param    string `json:"param"`    // POST parameter name for mini shells
	Password string `json:"password"` // key for logos / panel password for full
	Encode   string `json:"encode"`   // raw | base64 | obf (mini only)
	Comments bool   `json:"comments"`
	Minify   bool   `json:"minify"`
}

// GenResult is generated shell code and metadata.
type GenResult struct {
	Code     string   `json:"code"`
	Filename string   `json:"filename"`
	Lang     string   `json:"lang"`
	Kind     string   `json:"kind"`
	Size     int      `json:"size"`
	SHA256   string   `json:"sha256"`
	Warnings []string `json:"warnings,omitempty"`
}

// TimelineEvent is one audit row (also used for the RAW external operation log).
type TimelineEvent struct {
	ID      string  `json:"id"`
	TS      int64   `json:"ts"`
	Actor   string  `json:"actor"` // human | ai | plugin | system
	Action  string  `json:"action"`
	Session string  `json:"session,omitempty"`
	Summary string  `json:"summary"`
	OK      bool    `json:"ok"`
	Intent  *Intent `json:"intent,omitempty"`
	Hash    string  `json:"hash,omitempty"`
}

// Event is pushed to the UI over Wails events or SSE.
type Event struct {
	Seq    int64          `json:"seq"`
	TS     int64          `json:"ts"`
	Kind   string         `json:"kind"` // raw | terminal | reverse | session | tunnel | audit | toast
	Action string         `json:"action"`
	Text   string         `json:"text"`
	OK     bool           `json:"ok"`
	Data   map[string]any `json:"data,omitempty"`
}

// PluginInfo is a discovered plugin.
type PluginInfo struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Description  string   `json:"description"`
	Runtime      string   `json:"runtime"` // python | go | node | binary
	Enabled      bool     `json:"enabled"`
	Status       string   `json:"status"` // ready | disabled | error
	Path         string   `json:"path"`
	Builtin      bool     `json:"builtin"`
	Actions      []string `json:"actions"`
	Capabilities []string `json:"capabilities,omitempty"`
}

// PluginResult is the output of a plugin invocation.
type PluginResult struct {
	OK     bool           `json:"ok"`
	Output string         `json:"output,omitempty"`
	Data   map[string]any `json:"data,omitempty"`
	Error  string         `json:"error,omitempty"`
}
