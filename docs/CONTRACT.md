# Logos 施工契约（v1）

> 本文件是并行施工的唯一接口真相源。任何包实现都必须遵守这里的类型、方法签名和 JSON 形状；
> 发现契约需要变更时，不要擅自改别人的文件，把自己的建议写进最终汇报，由主代理统一收口。

## 0. 项目定位与技术栈

- 产品名：**Logos**（中文名「逻各斯」只用于文档/介绍，软件界面只用 `Logos`）。
- 根目录：`C:\Users\admin\Desktop\logos`（Go module：`logos`）。
- 形态：Wails v2.17.2 桌面壳 + Go 1.26（toolchain 1.27.5，自动切换）+ **无构建链的纯静态前端**（`frontend/src` 经 `go:embed all:frontend/src` 内嵌，参考 pwnbox）+ xterm.js 静态资源 + 本机 HTTP/SSE/RAW。
- 双模式：
  - 桌面：`runDesktop` 把 `*api.Core` 直接 `Bind`，前端通过 `window.go.api.Core.<Method>(...)` 调用；事件由 Wails `EventsEmit(ctx, "logos:event", evt)`。
  - 无头：`--headless --addr 127.0.0.1:9222 [--seed-demo] [--data dir]`，`api.ServeHeadless` 同端口提供静态前端 + `/api/invoke` + `/api/events`(SSE) + `/raw`。
- 数据：不追求 U 盘便携，不用系统钥匙串。仿蚁剑：单一本地数据文件 `data/db.ant`（JSON Lines 文档存储，见 §3），审计 `data/run/audit.jsonl`，插件目录 `data/plugins/`。
- 环境注意：Windows + Git Bash；`go` 自动切换工具链，GOPROXY=`https://goproxy.cn`。**不要提交/长期保留 `.php` 样本文件**（本机火绒会实时删除并可能影响测试），PHP 相关端到端测试只在临时目录运行时生成，并允许因杀软删除而 `t.Skip`。

## 1. 目录与所有权

| 目录/文件 | 所有者 | 说明 |
|---|---|---|
| `main.go`、`internal/model/types.go`、`docs/CONTRACT.md`、`go.mod`、`go.sum`、`internal/deps/` | 主代理 | 冻结，不要改 |
| `internal/store`、`internal/audit`、`internal/api` | core-agent | 核心引擎 / API / RAW / headless |
| `internal/payload`、`internal/transport`、`internal/generator` | payload-agent | 协议适配器、HTTP 客户端、WebShell 模板 |
| `internal/services` | services-agent | Redis/MySQL/FTP/SSH 等真实客户端 |
| `internal/tunnel`、`internal/plugins` | tunnel-plugin-agent | SOCKS5/转发/监听 + 插件宿主与样例 |
| `frontend/src/` | frontend-agent | `index.html` / `main.css` / `main.js` / `assets/` |
| `docs/` 其他、`README.md`、`scripts/` | 主代理/各代理只读 | 不要动别人的目录 |

现有桩文件（`internal/payload/payload.go` 等）由对应所有者**整体替换**；包对外签名以本契约为准。未列出的额外导出方法/文件随意，但不得破坏列出的签名。依赖已在 `go.mod`/`go.sum` 锁定（wails、gorilla/websocket、redis/go-redis/v9、go-sql-driver/mysql、jlaffaye/ftp、x/crypto、x/net）。**SMB 不做 go-smb2 库客户端**（模块源不可用），SMB 只做 TCP 探测/横幅，真实客户端留给后续插件。不要新增需要联网下载的依赖；如确需，先尝试默认 GOPROXY，并在汇报里说明。

## 2. Core 对外契约（`package api`，struct `Core`）

```go
type Options struct {
    DataDir  string
    Mode     string // "desktop" | "headless"
    Version  string
    SeedDemo bool
}
func NewCore(opts Options) (*Core, error)
func (c *Core) Start() error          // desktop: 按设置启动 RAW 监听；headless: no-op
func (c *Core) Shutdown()             // 停监听/隧道/插件，落盘
func (c *Core) SetEmitter(fn func(model.Event)) // 线程安全；nil 表示丢弃事件
func ServeHeadless(ctx context.Context, addr string, assets fs.FS, core *Core) error
// 以上函数签名被 main.go 直接引用。ServeHeadless 的 assets 已是 frontend/src 为根的 fs.FS。
```

`NewCore`：创建 `DataDir`、`DataDir/run`、`plugins` 目录；打开/初始化 store；写默认设置；初始化 payload 工厂所需的 transport、tunnel.Manager、services.Manager、plugins.Host（调用 `InstallSamples`）；`SeedDemo && 空库` 时写入演示数据（§6）。**不做网络监听**。

`Start`（desktop）：读设置，若 `RawEnabled` 则在 `RawAddr`（默认 `127.0.0.1:9222`）起 RAW HTTP 服务；绑定失败返回错误但不要 fatal。`SetRawEnabled(true)` 在 desktop 且未启动时也要能补起监听；`SetRawEnabled(false)` 关闭监听并吊销 token。

`SetEmitter` 需加锁；`emit` 产生 `model.Event`：`Seq` 全局递增（从 1 开始）、`TS` 毫秒时间戳，非阻塞调用 emitter（同步调用但要 recover，不能因前端异常影响引擎）。`ServeHeadless` 内部把 emitter 设为 SSE hub；headless 下 `/raw` 与静态/API 同端口，所以 **headless 模式 `Start` 不另起监听**，`RawHandler()` 直接挂到 headless mux。

### 2.1 方法清单（全部导出在 `*Core` 上，前端按名字调用）

```go
// 启动/设置
func (c *Core) Bootstrap() model.Bootstrap
func (c *Core) GetSettings() model.Settings
func (c *Core) SaveSettings(s model.Settings) error
func (c *Core) GetRawInfo() model.RawInfo
func (c *Core) SetRawEnabled(enabled bool) (model.RawInfo, error)
func (c *Core) RawHandler() http.Handler

// 会话与命令
func (c *Core) ListSessions() []model.Session
func (c *Core) SaveSession(s model.Session) (model.Session, error)
func (c *Core) DeleteSession(id string) error
func (c *Core) TestSession(id string) (model.TestResult, error)
func (c *Core) Exec(sessionID, command string) (model.ExecResult, error)
func (c *Core) WriteSession(sessionID, data string) error

// 文件
func (c *Core) ListFiles(sessionID, path string) ([]model.FileEntry, error)
func (c *Core) ReadFile(sessionID, path string) (model.FileContent, error)
func (c *Core) WriteFile(sessionID, path, content string, base64 bool) error
func (c *Core) DeleteFile(sessionID, path string) error
func (c *Core) Mkdir(sessionID, path string) error
func (c *Core) RenameFile(sessionID, oldPath, newPath string) error

// 隧道
func (c *Core) ListTunnels() []model.Tunnel
func (c *Core) CreateTunnel(req model.TunnelRequest) (model.Tunnel, error)
func (c *Core) StartTunnel(id string) error
func (c *Core) StopTunnel(id string) error
func (c *Core) DeleteTunnel(id string) error
func (c *Core) PreflightTunnel(req model.TunnelRequest) (model.TestResult, error)

// 服务连接
func (c *Core) ListServices() []model.ServiceConn
func (c *Core) SaveService(s model.ServiceConn) (model.ServiceConn, error)
func (c *Core) DeleteService(id string) error
func (c *Core) TestService(id string) (model.TestResult, error)
func (c *Core) CallService(id, op string, params map[string]any) (model.ServiceResult, error)

// 生成器
func (c *Core) GenerateShell(req model.GenRequest) (model.GenResult, error)

// 版本与自更新
func (c *Core) CheckUpdate() model.UpdateStatus
func (c *Core) ApplyUpdate() error

// 时间线 / 插件
func (c *Core) ListTimeline(limit int, actor string) []model.TimelineEvent
func (c *Core) RawLog(limit int) []model.TimelineEvent
func (c *Core) ListPlugins() []model.PluginInfo
func (c *Core) SetPluginEnabled(id string, enabled bool) error
func (c *Core) InvokePlugin(id, action string, params map[string]any) (model.PluginResult, error)
```

**错误约定**：业务失败（目标不可达、协议错误、参数非法、找不到对象）返回 Go `error`；`TestSession/TestService/PreflightTunnel` 这类探测把“连接失败”放进 `TestResult{OK:false,Message:err.Error()}` 且返回 `nil` error（对象不存在才返回 error）。Wails / headless 会把 error 作为失败响应，前端统一 toast/错误块。

### 2.2 行为细节

- **SaveSession**：`ID==""` 生成 `s-<6位hex>`；默认 `Kind="webshell"`、`Lang="php"`、`Payload="mini_raw"`、`Param="lgs"`、`Encode` 按 payload 推导（mini_base64→base64、mini_obf→obf，其余 raw）、`State="offline"`、`Capabilities` 保留传入或空、`CreatedAt/UpdatedAt` 毫秒。URL 必填（reverse/listener 可空）。更新时保留 `CreatedAt`。密码/密钥明文存 `db.ant`（蚁剑风格），**不得写入审计或事件文本**。写审计 `actor="human" action="session.save"`；emit kind `"session"`。
- **DeleteSession**：若为 reverse 会话先 `CloseConn`；删除并审计；它关联的隧道若 `SessionID` 相同则 `StopTunnel` 但保留隧道记录（或一起停，前端自行过滤）；返回 error 仅当不存在。
- **TestSession**：仅 `Kind=="webshell"`；用 payload client `Test`，超时 15s；成功时更新 `State`（`OK`→`online` 或 `degraded`；`!OK`→`offline`）与 `Capabilities` 落盘；捕获错误返回 `TestResult{OK:false, Message: err.Error()}`。reverse 会话直接返回 `{OK:true, Message:"reverse shell 在线"}`（若 State==online）否则 `{OK:false,Message:"连接已断开"}`。
- **Exec**：webshell → 新建 payload client（timeout 90s），`Exec(command)`；把结果摘要（`$ command\nstdout…`，保留最近 48 个块/64KB）写入该会话的 `screen` 环形缓冲；审计 `action="exec"` summary 为命令前 120 字符（脱敏）；emit kind `"terminal" action="exec"`，`Data{"sessionId":id,"command":cmd,"exitCode":n,"durationMs":d}`，`Text` 简短摘要。reverse 会话返回 error `"reverse shell 请使用 WriteSession"`。空命令报错。
- **WriteSession**：仅 reverse；从 `Session.Extra["connId"]` 取连接调用 `tunnel.Manager.WriteConn(connId, data)`；webshell 返回 error。
- **文件**：调用 payload client 对应方法（timeout 60s）；`WriteFile` 直接透传 base64 标志；成功写审计（`file.write/file.delete/file.mkdir/file.rename`，summary 只含路径，不含内容）；失败返回 error。
- **文件读返回**：`payload.Client.Read` 负责把二进制转 base64 并置 `FileContent.Base64=true`；文本文件 `Content` 为 UTF-8 文本、`Base64=false`；`Size`、`SHA256` 必填。`ReadFile` 原样返回。
- **隧道**：
  - `CreateTunnel`：校验 kind ∈ {socks5, forward, listen}；`ListenAddr` 为空时默认 socks5→`127.0.0.1:1080`、forward→`127.0.0.1:13306`；forward 必须有 `TargetAddr`；listen 必须有 `ListenAddr`（默认 `0.0.0.0:4455`）。生成 `tun-<6hex>`，`State="stopped"`，落盘并审计，emit。
  - `StartTunnel`：调用 `tunnel.Manager.Start(t)`；成功后把返回的 `Tunnel` 状态/解析后的地址/错误落盘，emit kind `"tunnel"`，审计；失败时 `State="error"` 落盘并返回 error。
  - `ListTunnels`：合并 `Manager.Status(id)` 的实时状态/连接数。
  - `PreflightTunnel`：调用 `Manager.Preflight`。
  - **反连监听**：Core 初始化 `tunnel.NewManager(c.onTunnelNotify)`；收到 `kind="reverse", action="connected", data{tunnelId,connID,remote,listenAddr}` → 创建/覆盖 Session：`ID="rev-"+connID`、`Name=remoteHost+" 反连"`、`Kind="reverse"`、`Lang="shell"`、`Payload="reverse"`、`URL=remote`、`State="online"`、`Capabilities=[exec,pty]`、`Group=隧道名`、`Extra{tunnelId,connId,remote}`，落盘、审计、emit kind `"reverse"`；`kind="terminal", action="output", data{connID,text}` → emit kind `"terminal"`，`Data{"sessionId":"rev-"+connID,"connId":...,"output":text}`（`Text` 可空或截断摘要）；`kind="reverse", action="disconnected", data{connID}` → 对应会话 `State="offline"` 落盘并 emit。
- **服务**：`SaveService` 默认 `Type="redis"`、`Port` 按类型默认端口（redis 6379 / mysql 3306 / ftp 21 / smb 445 / ssh 22 / memcached 11211 / mongodb 27017 / elasticsearch 9200 / generic 0），生成 `svc-<6hex>`；其他字段保留；审计 summary 仅 `name type host:port`，绝不含密码。`DeleteService` 删除并审计。`TestService` 调 `services.Manager.Test`（超时 15s），把 `State` 更新为 online/offline 落盘，返回 `TestResult`；对象不存在才 error。`CallService`：解析 `TunnelID`——若指向运行中的 socks5 隧道，把 `conn.Extra["proxy"]="socks5://"+tunnel.ListenAddr`；然后 `services.Manager.Call(ctx, conn, op, params)`（timeout 30s），返回结果并写审计 `actor="human" action="service.<type>.<op>"`；协议错误返回 error；**绝不把密码写入审计/事件**。
- **GenerateShell**：调 `generator.Generate(req)` 原样返回；写审计 `shell.generate`（仅 kind/lang/filename，不含源码/密码）；不 emit 必要事件。
- **时间线**：`ListTimeline(limit, actor)`：`actor==""` 返回全部，否则精确匹配（小写）；最新在前；`limit<=0` 默认 200，上限 1000。`RawLog` = `ListTimeline(limit,"ai")`。
- **设置**：`SaveSettings` 校验 `Theme ∈ light/dark`、`AIMode ∈ visible/silent`、`RawAddr` 空则默认 `127.0.0.1:9222`；`RawEnabled` 字段由 `SetRawEnabled` 管理，`SaveSettings` 忽略传入的 `RawEnabled`（保留当前实际值）；`TerminalFontSize` 夹在 12..18；落盘、emit kind `"session"`? 用 `"settings"` action `"save"` 即可（非必需）。
- **RAW token**：`SetRawEnabled(true)` 生成 32 位 hex 随机 token，`RawInfo{Enabled:true, Endpoint:"http://"+RawAddr, Token, Mode:AIMode}`；`false` 时清空 token 并停止监听（desktop）。`GetRawInfo` 用当前设置与 token 组装。可选：把 token 同步写 `DataDir/run/raw_token.txt`（0600），便于外部脚本读取。
- **插件**：`ListPlugins` 直接返回 `plugins.Host.List()`；`SetPluginEnabled` 调 host 并审计；`InvokePlugin` 调 host，写审计 `actor="plugin" action="plugin.<id>.<action>"`，emit kind `"audit"`。
- **更新**：`CheckUpdate() model.UpdateStatus` 读取 `LOGOS_UPDATE_URL`（默认 `https://github.com/ProbiusOfficial/logos/releases/latest/download/manifest.json`）与 `LOGOS_UPDATE_MIRROR` 镜像，选择 `GOOS-GOARCH` 通道并比较语义化版本（忽略 `+build` 元数据）；结果字段 `current/latest/hasUpdate/published/channel/patchAsset/downloadSize/fullSize/updateMode/canAutoUpdate/note`。`Offline=true` 时不得发起网络请求，直接返回提示。`ApplyUpdate() error`：拉取 manifest → 选中当前版本的增量补丁（无补丁/失败/校验不符回退完整包）→ SHA-256 校验 → `replace` 原地替换并重启（追加 `--after-update=<pid>`）；进度通过 `kind="update"` 事件推送 `data{phase,pct}`（`start/download/verify/install/restart/error`）；全程写 `actor="system" action="update"` 审计（不含 token/密钥）。manifest schema 1 见 README「自更新与发布」。

### 2.3 RAW 本机接口（`RawHandler`）

- `POST /raw`（仅此方法；其他方法 405）。校验 `Authorization: Bearer <token>`；未开启或无 token 返回 403 JSON；token 不匹配 401。仅监听 `127.0.0.1`。
- 请求体：`{"action":"...","params":{...},"intent":{...}}`（`intent` 可为 null）。
- 响应体统一 200 JSON：`{"ok":true,"action":"...","result": <any>,"error":""}` 或 `{"ok":false,"action":"...","result":null,"error":"..."}`。解析失败 400。
- 动作（大小写敏感）：
  - `health` → `{"mode":AIMode,"version":version,"sessions":<已脱敏会话摘要数组>` `{id,name,url,lang,state}` `>}`；emit raw 事件 `health`。
  - `screen` params `{"sessionId":"...","lines":80}` → `{"sessionId":...,"output":"..."}`（来自持久化环形缓冲，重启后仍可读）。
  - `exec-visible` params `{"sessionId":"...","command":"..."}` → `model.ExecResult`（内部以 actor=ai 执行；成功后会将会话状态落盘为 `online`；emit raw 事件 `exec-visible`，text 形如 `<cmd> → <exit code / 摘要>（<dur>s · 意图 <evidence>）`；当 `AIMode=visible` 时额外 emit `kind:"terminal", action:"exec"` 事件，`data` 携带 `sessionId/command/exitCode/durationMs/stdout/stderr/ai:true`，前端据此在终端生成可见命令块；`silent` 模式不 emit terminal 事件；不把密码写事件）。
  - `file.list` `{sessionId,path}` → `[]FileEntry`；`file.read` `{sessionId,path}` → `FileContent`；`file.write` `{sessionId,path,content,base64}` → `{"written":true}`；`file.delete` `{sessionId,path}` → `{"deleted":true}`；`file.mkdir` 同上。
  - `session.list` → 脱敏会话数组（同 health）。
  - `tunnel.list` → `[]Tunnel`；`tunnel.start` `{id}` → `{"started":true}`；`tunnel.stop` `{id}` → `{"stopped":true}`。
  - `service.call` `{id,op,params}` → `ServiceResult`；`plugin.invoke` `{id,action,params}` → `PluginResult`；`plugin.list` → `[]PluginInfo`。
  - 未识别 action → `{ok:false,error:"unknown action"}`。
- 每个动作都写审计 `actor="ai"`（如果带 intent 则存入 `Intent`）、emit `kind:"raw"` 事件；事件/审计 text 使用简短摘要（如 `exec-visible whoami → www-data（0.31s · 意图 L1）`、`file.list /var/www/html → 6 项`、`health mode=visible · 自由接管`、`screen 80 行`、`tunnel.start tun-abc123`）。`Result` 不进入事件流（只进 HTTP 响应与审计摘要）。

### 2.4 Headless 服务（`ServeHeadless`）

- 调用 `core.Start()`，把 emitter 设为 SSE hub 广播（`Channel` 缓冲 64，慢客户端丢事件）；`defer core.Shutdown()`。
- 路由：
  - `POST /api/invoke`：body `{"method":"Exec","args":["s1","id"]}`；用 `reflect` 在 `*Core` 上找导出方法，按方法参数类型 `json.Unmarshal` 每个 arg（缺参报错），调用；返回 `200 {"ok":true,"result":...}` 或 `{"ok":false,"error":"..."}`（panic recover 成 error）。方法不存在 → error。返回 HTTP 200（约定如此，前端根据 `ok` 判断）。
  - `GET /api/events`：SSE，`Content-Type: text/event-stream`，每条 `data: <json>\n\n`，25s 注释心跳 `: ping\n\n`，`Flush`；ctx 结束或客户端断开退出。
  - `/raw`、`/raw/*` → `core.RawHandler()`。
  - 静态：`GET /` → `index.html`；按 `assets fs.FS` 提供 `/main.css`、`/main.js`、`/assets/...`；正确 Content-Type（html/css/js/svg/png/ico/json）；`Cache-Control: no-store`；不存在返回 404；只允许 GET/HEAD。
  - 监听 `addr`（若 `:0` 可用）。`http.Server` 设 `ReadHeaderTimeout`；`ctx.Done()` 时 `Shutdown` 5s 超时；`ErrServerClosed` 返回 nil。绑定失败立即返回 error。

## 3. 存储与审计（core-agent 自定实现，遵守下列语义）

- **Store**：`DataDir/db.ant`（JSON Lines，类似蚁剑 NeDB：每行一个 JSON 变更记录，启动重放，退出/行数过多时压缩为最新快照）。集合：`sessions`、`tunnels`、`services`、`settings`、`meta`。写入 `fsync` 可选但重启后必须能读回；文件权限 0600。并发安全。不要用 SQLite/CGO。
- **Audit**：`DataDir/run/audit.jsonl`，追加写，行内 `model.TimelineEvent` JSON；`Hash = hex(sha256(prevHash + "\n" + canonicalJSON(eventWithoutHash)))`，首条 prev 为空串；同时保留 `PrevHash` 不需要对外。启动时读取末尾 hash 续链。文本字段做基本脱敏（正则替换 `password=...`、`pass=...`、`token=...`、`Bearer xxx`、URL 中 `?pass=` 等为 `***`）。`List` 读取全文件（可缓存）返回最新在前；损坏行跳过。`ID` 用 `ev-<递增序号或hex>`。读取时 `TS` 毫秒。

## 4. Payload 协议与生成器（payload-agent）

### 4.1 `internal/payload`

```go
type Options struct { HTTPClient *http.Client; Timeout time.Duration; UserAgent string }
func NewClient(sess model.Session, opts Options) (*Client, error)
func (c *Client) Test(ctx) (model.TestResult, error)
func (c *Client) Exec(ctx, command string) (model.ExecResult, error)
func (c *Client) List(ctx, path string) ([]model.FileEntry, error)
func (c *Client) Read(ctx, path string) (model.FileContent, error)
func (c *Client) Write(ctx, path, content string, base64 bool) error
func (c *Client) Delete(ctx, path string) error
func (c *Client) Mkdir(ctx, path string) error
func (c *Client) Rename(ctx, oldPath, newPath string) error
```
- 支持：`Lang=="php"` 且 `Kind=="webshell"`；`Payload ∈ {mini_raw, mini_base64, mini_obf, logos}`。其他返回明确 error（JSP/ASPX/`full`/reverse：`"…将在后续版本支持"`）。Options.HTTPClient 为空时用 30s 默认 client；UserAgent 默认 `Logos/0.1`。
- **一句话小马（mini_*）**：向 `sess.URL` POST `application/x-www-form-urlencoded`，字段名 `sess.Param`（默认 `lgs`），值为 PHP 代码：`mini_raw` 原样；`mini_base64` = base64(code)；`mini_obf` = reverse(base64(code))（与生成器 `strrev(base64_decode(...))` 对应）。附加 `sess.Headers`。
  - PHP 代码由 Go 生成，最终用 marker 输出 JSON 的 base64：`echo "\nLOGOS_JSON_BEGIN".base64_encode(json_encode($r))."LOGOS_JSON_END\n";` 客户端截取 `LOGOS_JSON_BEGIN`/`LOGOS_JSON_END` 之间内容，base64 解码后 JSON 解析。错误信息也走同一结构或返回 HTTP 非 200 时包含 body 片段。响应体上限 32MB。
  - `exec` wrapper：优先 `proc_open`（descriptor 0/1/2 pipe，读 stdout/stderr，`proc_close` 取退出码）；不可用时 `shell_exec($cmd.' 2>&1')`，code=-1。命令通过 base64 传递避免引号转义问题。返回 `{"out":..,"err":..,"code":N}`。
  - `list`：`scandir`（过滤 `.`/`..`），`is_dir`，`filesize`，`substr(sprintf('%o', fileperms()),-4)`，`date('Y-m-d H:i', filemtime)`，返回 `{"entries":[...]}`。路径用 base64 传递。相对路径由 PHP 进程 cwd 决定。
  - `read`：`file_get_contents` → `{"content":base64_encode($data),"base64":true,"size":N}`；不存在返回 `{"ok":false,"error":...}`。
  - `write`：`{"path":..,"content":base64,"base64":true}` → `file_put_contents`（自动建父目录）；`delete`：文件 `unlink`，目录递归删除；`mkdir`：`mkdir($p,0777,true)`；`rename`。
- **Logos 专用 Shell（`payload=="logos"`）**：
  - 密钥 `k = SHA256(password + "/logos/v1")` 原始 32 字节；AES-256-GCM；nonce 12 字节随机；tag 16 字节。
  - 请求：`POST sess.URL`，`Content-Type: text/plain`，body = base64(nonce || ciphertext || tag)，明文 = JSON（`op` ∈ ping/exec/list/read/write/delete/mkdir/rename）。附加 `sess.Headers`，User-Agent 默认 `Logos/0.1`。
  - 响应：body = base64(nonce2 || ct2 || tag2)，用同一密钥解密成 JSON；`ok:false` 时返回 `error` 字段作为 Go error；响应非 200/解密失败/超时给出可读 error。
  - 请求/响应 JSON 字段：
    - `ping` → `{"op":"ping"}`；响应 `{"ok":true,"ops":["exec","list","read","write","delete","mkdir","rename"],"cwd":"...","uid":0,"uname":"...","php":"..."}`。
    - `exec` `{"op":"exec","cmd":"..."}` → `{"ok":true,"out":"...","err":"...","code":0}`。
    - `list` `{"op":"list","path":"..."}` → `{"ok":true,"entries":[{"name":"a","path":"/x/a","type":"file|dir","size":12,"perm":"0644","modTime":"2026-12-15 09:12"}]}`。
    - `read` `{"op":"read","path":"..."}` → `{"ok":true,"content":"<base64>","base64":true,"size":N}`。
    - `write` `{"op":"write","path":"...","content":"<base64>","base64":true}` → `{"ok":true,"written":N}`。
    - `delete` `{"op":"delete","path":"..."}` → `{"ok":true}`；`mkdir` `{"ok":true}`；`rename` `{"op":"rename","old":"...","new":"..."}` → `{"ok":true}`。
  - Go 侧 `Read`：解码 base64 后若为合法 UTF-8 且不含 NUL → 文本 `Content`、`Base64=false`；否则保留 base64、`Base64=true`；都要填 `Size`、`SHA256`（对原始字节）。
  - `Test`：logos 发 `ping`，mini 发最简单 `echo`（wrapper 返回 JSON）；记录 LatencyMs，`Capabilities=["exec","file"]`，Message 例如 `php <ver> · <uname>`；失败返回 `TestResult{OK:false,LatencyMs,Message}` 且 nil error（超时/HTTP 错误也一样）。
  - `Exec` 的 `BlockID` 可空（Core 不依赖），`DurationMs` 必须实测，`Command` 原样回填。
- **internal/transport**：
  ```go
  func NewHTTPClient(proxy string, timeout time.Duration) (*http.Client, error)
  func DialContext(proxy string) (func(ctx context.Context, network, addr string) (net.Conn, error), error)
  ```
  `proxy==""||"direct"` 直连；`socks5://host:port`（可带 user:pass）通过 `golang.org/x/net/proxy`（或手写 SOCKS5 支持认证） dial；非法 scheme 返回 error；timeout 同时设拨号/响应头/总超时（HTTPClient.Timeout=timeout）。不读环境 HTTP_PROXY（避免误走本机代理）。

### 4.2 `internal/generator`

`func Generate(req model.GenRequest) (model.GenResult, error)`，只做 PHP（`lang` 为空默认 php；jsp/aspx 返回 error `"JSP/ASPX 生成器将在后续版本提供"`；`kind` 空默认 mini；`encode` 空默认 raw；`param` 空默认 `lgs`，必须匹配 `^[A-Za-z_][A-Za-z0-9_]{0,32}$`）。
- **mini**（`Kind=="mini"`）：按 `Encode` 输出与 §4.1 客户端严格匹配的三种模板；`Comments=true` 在 `<?php` 后加 `/* <6位随机hex> */` 风格注释（随机值用 crypto/rand）；`Minify=true` 去掉模板中非必要空白换行（但注释内容保留）。文件名：raw→`shell.php`、base64→`shell_b64.php`、obf→`shell_obf.php`。返回值含 `Size=len(Code)`、`SHA256=hex(sha256(Code))`。
- **logos**（`Kind=="logos"`）：输出完整 PHP（`<?php ...`），Post 原始 body 为 base64(nonce||ct||tag)，使用 `hash('sha256', '<PASSWORD>' . '/logos/v1', true)` 派生密钥，`openssl_decrypt($ct,'aes-256-gcm',$k,OPENSSL_RAW_DATA,$iv,$tag)`；完整实现 §4.1 所有 op；响应 `base64_encode($nonce2 . $ct2 . $tag2)`；`Password` 必填且长度 ≥ 6（否则 error，建议提示至少 8 位）；PASSWORD 用单引号安全转义（`\` 与 `'`）；文件名 `logos.php`；`Comments` 加头部注释；`Minify` 可选（只压缩模板自身换行，不能破坏字符串/协议）。PHP 需兼容 7.3（不要用箭头函数/str_contains/8.x 语法）。
- **full**（`Kind=="full"`）：生成功能木马/面板型 `tunnel.php`（session 登录密码 + `cmd`/`ls`/`get`/`put`/`tunnel` 动作的 PHP 骨架），不要求与 payload.Client 对接（客户端会拒绝 `full`）；Password 为空用 `change-me` 并在 `Warnings` 提示修改；文件名 `tunnel.php`。
- 所有输出不要写盘；测试只在内存断言，或在 `t.TempDir()` 临时生成 PHP 做真实执行测试（见 §7）。

## 5. 服务客户端（services-agent）

```go
func NewManager() *Manager
func (m *Manager) Call(ctx context.Context, conn model.ServiceConn, op string, params map[string]any) (model.ServiceResult, error)
func (m *Manager) Test(ctx context.Context, conn model.ServiceConn) (model.TestResult, error)
```
- **代理**：`conn.Extra["proxy"]` 若为 `socks5://host:port`，所有 TCP 连接走该 SOCKS5（`golang.org/x/net/proxy`）；否则直连。`TunnelID` 解析由 Core 做，services 不需要查隧道。
- **实现真客户端**：Redis（go-redis/v9）、MySQL（database/sql + go-sql-driver/mysql）、FTP（jlaffaye/ftp）、SSH（golang.org/x/crypto/ssh，密码/私钥，`HostKeyCallback` 接受任意主机 key 并注释说明用于授权测试）。Memcached 可用原生 TCP 文本协议做 `version/stats/get`（可选加分）；Elasticsearch 可用 net/http GET `_cluster/health` / `_cat/indices?format=json`（可选）。**SMB/MongoDB/其他暂不做协议客户端**：Test 做 TCP 连接+可选读 banner（SMB 可发 NetBIOS/SMB negotiate 前几个字节或直接 TCP 连接）；Call 返回明确 error `"该服务首版仅支持连通性探测，完整客户端将在后续版本或插件中提供"`。SMB 不要引入新库。
- **Ops 契约（前端依赖，必须完全一致）**：
  - Redis：`keys` params `{"pattern":"*"}` → `Data{"keys":[]{"key","type","ttl","size"}}`（KEY 用 SCAN 或 KEYS，过滤 pattern，限制前 500 个；TYPE、TTL、MEMORY USAGE 不可用时 size=0）；`get` `{"key":"k"}` → `Data{"key","type","ttl","value"}`（string 原值；hash/list/set/zset 用合适字符串表示；value 截断 256KB）；`cmd` `{"command":"GET foo"}` 或 `{"args":["GET","foo"]}` → `Data{"reply":"..."}`（用简单 shell 风格分词支持引号；未知参数报错）；`ping` → `Data{"message":"PONG"}`。
  - MySQL：`databases` → `Data{"databases":[]string}`；`tables` `{"database":"db"}` → `Data{"tables":[]string}`；`query` `{"database":"db","sql":"SELECT ..."}` → `Data{"columns":[]string,"rows":[][]any,"rowCount":N,"affected":N,"durationMs":N}`（最多 500 行，`rows` 值统一转 string/nil；非 SELECT 用 RowsAffected）。DSN 需 `parseTime=true&multiStatements=false&timeout=...` 并对 database 名转义；`database` 为空时不带 DB（可执行 `SHOW DATABASES` 等）。
  - FTP：`pwd` → `Data{"path":"/"}`；`ls` `{"path":"/"}` → `Data{"path":"/","entries":[]model.FileEntry}`（Path 为完整路径；Type dir/file/link；Perm 用 `f.Type.String()` 或权限串；ModTime 字符串）；`read` `{"path":"/a","maxBytes":262144}` → `Data{"content":"...","base64":false,"size":N,"sha256":"..."}`（二进制→base64+`base64:true`；超 maxBytes 截断）；`write` `{"path":"/a","content":"...","base64":false}` → `Data{"written":N}`；`delete` `{"path":"/a"}` → `Data{}`（文件 DELETE，目录 RemoveDirRecur）；`mkdir` `{"path":"/dir"}` → `Data{}`。
  - SSH：`exec` `{"command":"id"}` → `Data{"stdout":"...","stderr":"...","exitCode":0}`（分别捕获 stdout/stderr，exit status 解析；超时 25s）；`ping` → `Data{"message":"ok"}`。
  - Memcached（若实现）：`version` → `Data{"version":"..."}`；`stats` → `Data{"stats":map[string]string}`；`get` `{"key":"k"}` → `Data{"value":"..."}`（不存在为 `""`）。
  - Elasticsearch（若实现）：`health` → `Data` 为 JSON 对象（status/cluster_name/number_of_nodes…）；`indices` → `Data{"indices":[]string}`。
  - `ping` 对所有类型：可用的协议直接执行探测，否则 TCP 连接成功 → `Data{"message":"tcp connected"}`。
- **Test**：测延迟与认证；`OK=true` 时 `Message` 简短（如 `redis PONG · v7.x`、`mysql ok · 8.0.x`、`ftp login ok`、`ssh ok`、`tcp connected`）；失败返回 `TestResult{OK:false,LatencyMs,Message:err.Error()}` 且 nil error。`Call` 失败返回 Go error。
- 连接用 `context` 超时控制；Redis 地址 `host:port`；MySQL 用 `mysql.Config{User,Passwd,Net:"tcp",Addr,DBName,Timeout,ReadTimeout,AllowNativePasswords:true}`；SSH `ssh.Dial` 在 ctx 取消时关闭（用 `net.Dialer.DialContext` + `ssh.NewClientConn` 以支持超时/代理）；FTP `ftp.DialWithContext` + `DialWithTimeout`? 用 `ftp.Dial(addr, ftp.DialWithContext(ctx))` 并设置 `Conn.Timeout`（当前库支持）；FTP 记得 `Quit()` 并忽略退出错误。
- 单元测试：尽量用纯 Go 假服务（net.Listen 写最小协议）测 FTP/SSH 解析或至少参数校验/错误路径；Redis/MySQL 真实集成测试可跳过。`go test ./internal/services` 必须通过（不依赖外网/真实服务）。

## 6. 演示种子（core-agent，`SeedDemo && 空库`）

- Sessions：
  - `s-web01` web-01：`http://10.10.20.14/shell.php`，php，webshell，`logos`，param `lgs`，password `Logos_2026_9f2c`，state `online`，caps `["exec","file","tunnel","svc"]`，group `内网靶场 04`
  - `s-web02` web-02：`http://10.10.20.22/shell.jsp`，jsp，webshell，`jsp_raw`，param `lgs`，state `online`，caps `["exec","file"]`，group 同上
  - `s-cache03` cache-03：`http://10.10.20.31/shell.php`，php，webshell，`mini_base64`，param `lgs`，password `cache_key`，state `degraded`，caps `["exec","file"]`，group 同上
  - `rev-demo` 10.10.30.8：Kind reverse，Lang shell，Payload reverse，URL `10.10.30.8`，state `online`，caps `["exec","pty"]`，group `内网靶场 04`，Extra `{"tunnelId":"tun-listen1","connId":"demo","remote":"10.10.30.8:51234"}`
- Tunnels（state 一律 `stopped`，避免误报运行中）：
  - `tun-socks1`：SOCKS5 :1080 → 10.10.30.0/24，kind socks5，sessionId `s-web01`，listenAddr `127.0.0.1:1080`
  - `tun-fwd1`：FWD :13306 → 10.10.30.5:3306，kind forward，sessionId `rev-demo`，listenAddr `127.0.0.1:13306`，targetAddr `10.10.30.5:3306`
  - `tun-listen1`：反向监听 :4455，kind listen，listenAddr `0.0.0.0:4455`，sessionId `""`
- Services（state `unknown`，id `svc-redis` 等）：redis 10.10.30.5:6379 password `redispass`；mysql 10.10.30.5:3306 user root password `root123`；ftp 10.10.20.22:21 user ftp password `ftp`；smb 10.10.30.8:445 user `guest`；ssh 10.10.30.8:22 user dev password `dev`；memcached 10.10.30.5:11211；mongodb 10.10.30.5:27017；elasticsearch 10.10.30.5:9200。
- 首次种子同时写两条审计：`system seed 演示数据已载入`（actor system, ok true）。

## 7. 隧道与插件（tunnel-plugin-agent）

- `internal/tunnel` 按桩文件签名实现；`Notify` 线程安全调用（不要持锁回调，避免死锁）。
  - `socks5`：`net.Listen("tcp", t.ListenAddr)`；每连接做无认证 SOCKS5 握手（RFC1928 CONNECT，仅 ATYP IPv4/域名/IPv6，CMD=CONNECT），回成功响应后双向 `io.Copy`；上游拨号：`t.Upstream` 为空直连，否则 `socks5://...`（含可选 user:pass）走 SOCKS5 客户端。计数：活跃连接数，`Status` 返回（`running`/`stopped`/`error`）。`ListenAddr` 端口为 0 时解析真实地址回填到返回的 Tunnel.ListenAddr。
  - `forward`：`net.Listen("tcp", t.ListenAddr)`，每个连接拨 `t.TargetAddr`（直连或经 `t.Upstream` socks5），双向复制，记录连接错误/计数。
  - `listen`：`net.Listen("tcp", t.ListenAddr)`；accept 后生成 `connID`（`c1`、`c2`…或随机 hex），登记到 map[connID]conn；emit `Notify("reverse","connected", remoteAddr, true, {"tunnelId":t.ID,"connID":cid,"remote":remote,"listenAddr":actual})`；goroutine 读 conn（1024B buffer）→ `Notify("terminal","output", "", true, {"tunnelId":t.ID,"connID":cid,"output":string(buf[:n])})`，读到 EOF/错误 → 关闭并从登记移除 → `Notify("reverse","disconnected","",false,{"tunnelId":t.ID,"connID":cid})`；`WriteConn` 写数据（加锁/写超时 5s）；`CloseConn` 关闭连接。
  - `Stop(id)` 关监听、关该隧道所有连接，等待 goroutine 退出（不要长时间阻塞）；`StopAll()` 全部；重复 Start 同 ID 先 Stop 旧的（幂等）。`Upstream` 非法返回 error。
  - `Preflight(req)`: socks5/listen → 尝试 `net.Listen("tcp", addr)` 成功后立即关闭并返回 `{OK:true,Message:"listen addr available", LatencyMs}`；失败返回 OK:false；forward → 尝试 dial `TargetAddr`（经 Upstream 如有）3s 超时，成功即关并返回 OK:true + latency。`TargetAddr` 空等参数错误返回 OK:false。
- `internal/plugins`：
  - 目录 `data/plugins/<id>/plugin.json`：`{"id","name","version","description","runtime","command":["python","main.py"],"actions":["scan"],"capabilities":[...]}`；`command` 相对路径基于插件目录解析。`List` 扫描子目录（启动时/每次调用重新读目录），忽略坏 manifest（可返回 status error 的条目或跳过，需稳定）；`Enabled` 读 `pluginDir/.state.json`（map[id]bool，缺省 true）；`Status`: ready/disabled/error。
  - `InstallSamples()`：用 `//go:embed samples/*` 把内置样例写到插件目录（只在不存在时写，不覆盖用户修改）：`flag-collector`（python：`scan` 从 params.text 里正则提取 `flag{...}` / `CTF{...}` 返回 `{"flags":[...]}`）、`report-export`（python：`export` 把 params.timeline 渲染成 Markdown 摘要返回 `{"markdown":"..."}`）。样例脚本只用 Python 标准库，逐行 JSON 读写。
  - `Invoke(ctx, id, action, params)`：校验存在、启用、action 在 manifest.actions；`exec.CommandContext` 启动 command（工作目录=插件目录，超时默认 10s），stdin 写一行 JSON：`{"jsonrpc":"2.0","id":1,"method":"invoke","params":{"action":action,"params":params}}\n`，关闭 stdin；stdout 读一行 JSON 响应 `{"jsonrpc":"2.0","id":1,"result":{"ok":true,"output":"...","data":{...}}}` 或 `{"error":{"message":"..."}}`；返回 `model.PluginResult`；进程非零退出/stderr 片段放进 error/result.Error。stderr 不必阻塞（buffer 截断）。并发安全（每次新进程，不共享状态）。`Close()` 无长驻进程可 no-op。
  - 测试：`go test ./internal/tunnel ./internal/plugins`，覆盖 SOCKS5 握手转发（本地 echo server）、forward、listen 接收+WriteConn、插件样例（若系统有 python 则跑，否则 skip）。

## 8. 前端（frontend-agent）

- 文件：`frontend/src/index.html`、`frontend/src/main.css`、`frontend/src/main.js`（由现有的 `C:\Users\admin\Desktop\广铁20261418\webshell工具调研与方案\wsbox-ui-demo.html` 拆分/改造而来，**保持视觉与信息架构不变**）；已有 `assets/xterm/*`、`assets/brand/logos-mark.svg` 可直接引用；xterm CSS/JS 可在 index 引用备用。
- **品牌**：界面只用 `Logos`（窗口 title、顶栏、生成器、关于），不出现「逻各斯」「wsbox」「wsb」。
- **调用适配器**：
  ```js
  const binding = (window.go && ((window.go.api && window.go.api.Core) || (window.go.main && window.go.main.App))) || null;
  async function rpc(method, ...args) {
    if (binding && typeof binding[method] === 'function') {
      try { return await binding[method](...args); }
      catch (e) { throw new Error((e && (e.message || e)) + ''); }
    }
    const res = await fetch('/api/invoke', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ method, args }) });
    let payload; try { payload = await res.json(); } catch { throw new Error('后端无响应'); }
    if (!payload.ok) throw new Error(payload.error || 'rpc failed');
    return payload.result;
  }
  ```
- **事件**：`window.runtime && window.runtime.EventsOn` 存在 → `window.runtime.EventsOn('logos:event', fn)`；否则 `new EventSource('/api/events').onmessage = e => fn(JSON.parse(e.data))`。kind `raw` → 底部悬浮 RAW 事件流（5s 自动收起、可关闭，沿用 demo 样式；事件文本 = `event.text`，`event.ok` 决定 OK/ERR 颜色）；kind `terminal` 且 `data.sessionId` 是当前打开的 reverse 会话 → 追加输出；`window.runtime` 存在才显示窗口按钮（`window.runtime.WindowMinimise()` / `WindowToggleMaximise()` / `Quit()`），否则隐藏 `.win-controls`。
- **启动**：`Bootstrap()` → 应用 `settings.theme`、显示版本/模式；并行加载 `ListSessions()`、`ListTunnels()`、`ListServices()`、`ListTimeline(200,"")`、`ListPlugins()`；任何加载失败 toast 提示但不白屏。
- **必须接真实 API 的交互**（其余纯视觉保留）：
  1. 设置：主题切换（即时 + `SaveSettings`）、AI 模式下拉（`SaveSettings`）、AI 接管开关/按钮（`SetRawEnabled(!enabled)`，成功后更新状态栏 RAW 与设置页，token 变更刷新提示词）、复制接管提示词（用当前 `RawInfo.endpoint`/`token`，格式 `POST <endpoint>/raw` + `Authorization: Bearer <token>` + 可用 actions）、RAW 外部操作记录（`RawLog(50)`，空则隐藏）、离线开关持久化。`?page=`、`?wv=`、`?theme=` 预览参数可保留。
  2. 会话：侧边上下 50/50 会话树 + 文件面板保持；树由 sessions/tunnels 动态生成（按 `Group` 分组；隧道挂在 `SessionID` 对应会话下，`listen` 监听器作为独立节点；reverse 会话正常显示）。点击切换当前会话并刷新文件面板/头信息/文件页签；新建连接按钮（顶部 `+` 或会话头）打开真实表单弹窗（Name/URL/Lang 仅 PHP/Payload 四选/Param/Password/Proxy/Group），`SaveSession` 后可勾选测试（`TestSession`）并刷新；删除会话入口可放在表单/会话头菜单（`DeleteSession` 带确认）。
  3. 终端：输入框已是自适应 textarea（Enter 执行 / Shift+Enter 换行 / IME 不误触）；`Exec(current.id, cmd)` 真实命令块（stdout+stderr 合并展示，退出码/耗时；出错显示错误块）；预设 canned 输出删除；多行作为一条命令发送；粘贴弹窗「粘贴并运行」逐行 `Exec`；复制输出/复制命令/重跑保留；reverse 会话输入走 `WriteSession`，输出经事件流追加（简单只读+输入即可）；命令块上的 AI 意图字段从事件/审计取（普通人工执行显示 人工 / 审计无 intent 可省略）。
  4. 文件：左栏文件面板与工作台「文件」页签用 `ListFiles(current.id, path)` 渲染真实条目（目录可双击进入、面包屑返回）；上传（隐藏 `<input type=file>` 读 base64 → `WriteFile`）、新建文件夹（输入名字 → `Mkdir`）、刷新；选中显示大小/权限；下载（`ReadFile` → Blob 下载，base64 时先 decode）、编辑（`ReadFile` 文本 → 弹窗编辑 → `WriteFile`）、删除（确认 → `DeleteFile`）。文件页签保留传输队列/本地工作区视觉，队列可展示最近一次传输状态。空会话/无连接时给清晰空态与错误 toast。
  5. 隧道：页签与卡片用 `ListTunnels()` 按当前会话过滤（监听器在无会话时也展示或单独区）；启停 `StartTunnel/StopTunnel`、新建 `CreateTunnel`（弹窗或 prompt 选择 kind/监听地址/目标地址）+ 自动 Start、复制地址、预检按钮 `PreflightTunnel` 显示结果；连接数/状态实时来自后端；卡片按钮都可用。
  6. 服务：左侧列表用 `ListServices()`；Redis 面板按 §5 的 `keys`/`get`/`cmd` 接 `CallService`；MySQL 面板 `databases`/`tables`/`query`；FTP 面板 `ls`/`read`/`write`/`delete`/`mkdir`；SSH（及其他可用类型）提供命令执行 `exec`；通用面板提供「测试连接」`TestService` 并显示结果；新建连接弹窗的 26 种类型保留，保存时 `SaveService`（默认端口自填），成功后刷新列表并选中；删除入口可选。调用失败 toast 错误信息，不假装成功。
  7. 生成器：`GenerateShell({lang,kind,param,password,encode,comments,minify})`（输入变化防抖 ~150ms）实时刷新代码/文件名/大小/警告；复制、下载（Blob）、写入当前会话（`WriteFile(current.id, 会话目录 + filename, base64(code), true)`，默认目录可从当前路径取或 `/var/www/html/`，失败 toast）；JSP/ASPX 选项保留但标「后续版本」并禁用；种类名称用「一句话小马 / Logos 专用 Shell / 功能木马」。
  8. 时间线：`ListTimeline(limit, actor)` 真实渲染（actor 筛选：全部=""、AI="ai"、人工="human"、插件="plugin"、系统="system"）；显示时间 HH:MM:SS、actor、action、session、summary、OK/ERR、intent 摘要；进入页面/收到事件/操作后刷新。
  9. 插件：`ListPlugins()` 渲染卡片（名称/版本/描述/运行时/动作/开关）；开关 `SetPluginEnabled`；「运行」按 plugin.actions 逐个或主按钮调用 `InvokePlugin(id, action, {})` 并把 `output`/`data` 展示在卡片下方或弹窗/toast；新建插件按钮保留提示（说明目录 `data/plugins/<id>/plugin.json`）。
  10. 目标页：统计卡（在线会话、隧道与监听=运行中隧道+监听器数量或总数）由真实数据计算；会话表由 `ListSessions()` 渲染（列：名称/地址/类型/状态/能力/延迟或—/打开）；「打开」切到工作台并选中；内网资产卡片用 sessions+services 动态列出。
- **不要**重新引入已删内容：左轨只有 工作台/目标/时间线/插件/设置(+关于)；不要阶段 stepper、Scope/授权范围字样、解释性大段文案（遵守「靠布局和状态表达」）。
- **质量**：`node --check frontend/src/main.js` 必须通过；所有静态 `data-demo` 占位交互要么保留为无害 toast，要么接到真实 API，不能点出假成功。界面在 1440×900 与 1280×800 不横向溢出；浅色/深色主题正常。可用 Chrome headless 截图验证（`"/c/Program Files/Google/Chrome/Application/chrome.exe" --headless=new --disable-gpu --hide-scrollbars --window-size=1440,900 --screenshot=... URL`），若后端已就绪可对着 `http://127.0.0.1:9222` 验证；后端未就绪时保证语法与结构完整并汇报。

## 9. 构建与验证约定

- 各代理只跑与自己包相关的：`go test ./internal/<你的包>`、`go vet ./internal/<你的包>`；全量构建/集成测试由主代理收口。因为其他包可能还是桩，**不要因为别人包未完成而修改别人的文件**。
- 不新建/长期保留 `.php` 文件在仓库内；测试临时目录用完清理（用 `t.TempDir()`；不要用 shell `rm`/shutil.rmtree，Windows 安全钩子会拦，Go 测试天然清理）。
- 汇报格式：完成内容、修改/新增文件清单、验证命令与结果、遗留问题/契约偏差。
