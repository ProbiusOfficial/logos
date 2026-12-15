# Logos

> 竞赛 / 授权靶场用的 WebShell 与内网作业工作台。中文名「逻各斯」仅用于文档与介绍，软件界面统一使用 **Logos**。

Logos 把「WebShell 连接 → 终端命令块 → 文件管理 → 正向/反向 Shell → 隧道 → 内网服务（Redis/MySQL/FTP/SSH 等）→ AI Raw 接管 → 审计时间线 → 插件」收进一个与 [pwnbox](../pwnbox) 同视觉语言的单文件桌面应用；同时支持无头模式，在 `127.0.0.1` 上提供同一套界面、API 与 RAW 接口。

- 当前版本：`0.1.0`
- 技术栈：**Wails v2.17 + Go 1.26 + 纯静态 HTML/CSS/JS（无 Node 构建，`go:embed` 内嵌）+ xterm.js 静态资源**
- 数据存储：仿蚁剑的单一本地数据文件 `data/db.ant`（JSON Lines），**不使用系统钥匙串、不做 U 盘便携模式**
- 配套文档：`docs/CONTRACT.md`（接口契约）、工作区 `webshell工具调研与方案/03_应用工程设计.md`（设计说明）、`01` 调研报告、`02` 初期方案

---

## 快速开始

### 1. 运行已构建的桌面版

```text
build\bin\logos.exe
```

首次启动会在用户目录创建 `~/.helloctf/logos/data/`（Windows 如 `C:\Users\<你>\.helloctf\logos\data`，内含 `db.ant`、`run/audit.jsonl`、`plugins/`）。也可用 `--data <dir>` 或环境变量 `LOGOS_DATA` 指定数据目录。

### 2. 无头模式（浏览器访问，方便预览 / 远程靶机 / 自动化）

```bash
# 在仓库根目录
go build -o logos.exe .
./logos.exe --headless --addr 127.0.0.1:9222 --seed-demo --data data-preview
```

- 浏览器打开 `http://127.0.0.1:9222/`
- `--seed-demo` 仅在数据文件为空时写入演示数据（`10.10.x.x` 等占位目标不可达，用于看界面；正常使用不要加）
- 无头模式下 `/api/invoke`、`/api/events`(SSE)、`/raw` 与静态前端共用同一个端口
- 仅监听回环地址；不要绑定到 `0.0.0.0`

### 3. 从源码构建

```bash
go build ./...            # 编译检查
go test ./...             # 全部测试（含真实 PHP 木马端到端）
wails build               # 重新生成 build/bin/logos.exe（会更新 frontend/wailsjs）
```

依赖说明：`go.mod` 已锁定；模块代理默认 `https://goproxy.cn`。

---

## 已实现功能

### 连接与终端

- **WebShell 类型（PHP）**
  - 一句话小马：`mini_raw` / `mini_base64` / `mini_obf`（变量混淆 + base64 + strrev）
  - **Logos 专用 Shell**：AES-256-GCM（`SHA256(password + "/logos/v1")`），请求/响应双向加密
  - JSP / ASPX 与面板型 `full` 暂未接入客户端（生成器可选择，但连接会明确提示后续版本支持）
- **会话管理**：增删改查、连通性测试、能力记录、分组树（WebShell / 反连 / 隧道节点）
- **终端**：命令块（stdout/stderr/退出码/耗时）、多行命令、自适应高度输入区、粘贴预览（多行不自动执行）、复制输出/命令、重跑；reverse 会话走 `WriteSession` + 事件流输出
- **文件**：列出/读取/写入/删除/新建目录/重命名，侧栏文件面板 + 工作台文件页签（上传、下载、编辑、路径导航、传输状态）
- **窗口与交互**：无边框窗口顶栏拖拽区 + 双击最大化；全局自定义右键菜单（会话树/文件/命令块/隧道/终端），输入框保留原生编辑菜单；会话右键重命名、编辑备注、移动分组（`PatchSession`）；右上「预输入」按钮可展开浮层编辑长命令后推送
- **窗口**：桌面窗口启动时按当前屏幕逻辑尺寸自适应（上限 1320×860）并居中显示，最小 1000×620，避免高 DPI 缩放下铺满全屏
- **Shell 扩展面板**：工作台右侧可折叠面板（概况、能力与升级、终端固化、快捷命令、隧道与回连、最近活动），右上角齿轮自定义组件开关与顺序，配置持久化在 `settings.extPanel`，快捷命令默认关闭
- **稳定 Shell（反向 / 正向 / 复用 Web 端口）**：WebShell 可通过命令通道写入 `tunnel.php` 式 PHP 代理并以目标 PHP CLI 后台启动，转为持久交互的稳定 Shell；除反向回连与正向 bind 外，新增「正向 Shell · 复用 Web 端口」模式，把 PTY 通道封装为 HTTP 请求复用现有 Web 端口（适合容器只映射一个 Web 端口或正向端口不可达），无需开放新端口、不依赖目标出站；正向 bind 连接时校验代理握手，避免误连 Web 服务。会话头、会话树与扩展面板展示类型标签（WebShell / 反向 Shell / 正向 Shell / 正向 Shell · HTTP）。稳定 Shell 的终端页签使用 **xterm.js 真实终端**：原始 PTY 字节流（ANSI 颜色、光标、全屏程序、Ctrl+C/Ctrl+D、方向键、Tab、粘贴）由事件流直接写入 xterm，键盘输入按原始字节经 `WriteSession` 直通目标 PTY；窗口或面板尺寸变化通过 `ResizeSession` 同步目标 PTY 行列（新代理 `agentProto=3`），切换会话/重开界面可经 `Screen` 恢复历史输出。稳定 Shell 同样支持文件管理（列出/读取/写入/删除/新建目录/重命名），通过带内文件帧由 PHP 代理直接执行；可在扩展面板能力区或文件页签按会话开启/关闭（`SetStableFiles`），关闭后不发送文件请求以避免影响连接稳定性；旧代理（`agentProto<3`）提示重新生成稳定 Shell。WebShell 仍按命令块展示结果并保留内联命令提示符与「预输入」浮层。
- **命令壳升级与命令桥**：`cmd_get` / `cmd_post` 不再直接报「目录加载失败」，文件页签展示升级引导；`UpgradeSession` 经命令通道分块写入并校验 Logos/mini Shell 后原地切换会话；可选 `SetCmdBridge` 启用降级文件能力（`file:cmd`）
- **终端固化**：`DetectTTY` 检测 tty/TERM/工具，`ApplyTTYFix` 启用 `script` 命令包装器（每条命令经伪终端执行）

### 正向 / 反向 Shell 与隧道

- **reverse 监听器**：`CreateTunnel(kind=listen)` → `StartTunnel` → 目标回连后自动创建 reverse 会话、进入会话树，支持 `WriteSession` 双向收发
- **端口转发**：`forward`，本地监听 → 目标地址（直连或经上游 SOCKS5）
- **SOCKS5 服务端**：`socks5`，支持 IPv4/域名/IPv6 CONNECT，支持上游 `socks5://[user:pass@]host:port` 链式代理
- **预检**：`PreflightTunnel` 检查监听地址/目标可达性
- 说明：当前隧道在 Logos 宿主机侧监听，出站为直连或已有 SOCKS5 链；**经 WebShell HTTP 通道的多路复用隧道（HTTP Mux）尚未实现**（路线图 M2）。

### 内网服务客户端

| 服务 | 状态 | 操作 |
|---|---|---|
| Redis | 真实客户端（go-redis/v9，支持代理） | `keys` / `get` / `cmd` / `ping` |
| MySQL | 真实客户端（database/sql + go-sql-driver/mysql，支持代理） | `databases` / `tables` / `query` |
| FTP | 真实客户端（jlaffaye/ftp，支持代理） | `pwd` / `ls` / `read` / `write` / `delete` / `mkdir` |
| SSH | 真实客户端（x/crypto/ssh，密码或私钥，支持代理） | `exec` / `ping` |
| Memcached | 原生文本协议 | `version` / `stats` / `get` |
| Elasticsearch | HTTP 客户端 | `health` / `indices` |
| SMB / MongoDB / 其他 | 仅 TCP 连通性探测 | `ping`/探测；完整客户端后续以插件提供 |
| 数据库/缓存/远程等 26 种类型 | 新建连接弹窗可选；未实现类型的 `Call` 会返回明确说明，不会伪造成功 | — |

- 服务连接可指定 `TunnelID` 指向运行中的 SOCKS5 隧道，由引擎解析为 `socks5://...` 代理后拨号。

### WebShell 生成器

- 语言：PHP（JSP/ASPX 选项在界面中禁用并标注后续版本）
- 形态：
  - **一句话小马**：支持原始 / Base64 / 变量混淆，参数名校验，可选随机注释/压缩
  - **Logos 专用 Shell**：完整 AES-256-GCM 协议实现（ping/exec/list/read/write/delete/mkdir/rename），输出 `logos.php`
  - **功能木马（面板型）**：`tunnel.php` 骨架（session 登录 + cmd/ls/get/put/tunnel），仅生成，客户端暂不支持直连
- 实时预览、大小/SHA-256、复制、下载、写入当前会话

### AI Raw 接管

- 顶栏「AI 接管」开关或设置页开关；开启生成 32 位 hex Bearer token，关闭即吊销并停止监听（桌面版）；token 轮换
- 无审批队列：自由接管；**意图机制**保留，`intent` 写入审计与事件（`hypothesis/expected/criteria/evidence`）
- 本机 `POST /raw`（默认 `127.0.0.1:9222`，仅回环），统一响应 `{ok, action, result, error}`
- 支持动作：`health`、`screen`、`exec-visible`、`file.list`、`file.read`、`file.write`、`file.delete`、`file.mkdir`、`session.list`、`session.save`、`stabilize`、`tunnel.list`、`tunnel.start`、`tunnel.stop`、`service.call`、`plugin.invoke`、`plugin.list`
- 所有动作写 `actor="ai"` 审计并发出 `raw` 事件；前端在底部悬浮窗显示事件流并自动收起
- 示例：

```bash
curl -s -X POST http://127.0.0.1:9222/raw \
  -H "Authorization: Bearer <token>" -H "Content-Type: application/json" \
  -d '{"action":"exec-visible","params":{"sessionId":"s-xxxxxx","command":"id"},"intent":{"hypothesis":"当前权限","criteria":"uid 输出","evidence":"L2"}}'
```

> 无头模式下 `RawInfo.endpoint` 自动等于实际监听地址（如 `--addr 127.0.0.1:9222` 之外的端口也会正确显示）。
>
> **端口冲突自动回退**：桌面版启用 AI 接管时若 `settings.rawAddr`（默认 `127.0.0.1:9222`）已被占用——例如同时开着无头预览或其他工具——会自动顺延尝试后续端口（`9223…`，最后交给系统分配），并把实际绑定的端点回显到状态栏与「复制接管提示词」；只有配置了非法地址（非回环主机名等）才会报错。无头模式不额外绑定端口，`/raw` 与 UI 共用同一端口。

### 时间线 / 审计 / 插件

- `data/run/audit.jsonl` 只追加 JSONL，SHA-256 哈希链 + 基本脱敏（`password=`、`token=`、`Bearer ...` 等）；时间线支持按 全部/AI/人工/插件/系统 筛选，最新在前
- 插件宿主：`data/plugins/<id>/plugin.json` + `command`，JSON-RPC over stdio，每行一条 JSON，10s 超时，启用状态见 `.state.json`
- 内置样例插件（Python 标准库，随首次启动写入）：
  - `flag-collector`：从文本/时间线提取 flag 并去重
  - `report-export`：将时间线/文本渲染为 Markdown 摘要
  - 界面可开关、运行并展示输出

### 版本与增量更新

- **检查更新**：`CheckUpdate()` 读取 `https://github.com/ProbiusOfficial/logos/releases/latest/download/manifest.json`（可用 `LOGOS_UPDATE_URL` 覆盖，`LOGOS_UPDATE_MIRROR` 逗号分隔镜像源兜底），按当前 `GOOS-GOARCH` 通道比较语义化版本；设置页「版本与更新」展示当前/最新版本、更新说明与预计下载体积
- **增量更新（BSDIFF40）**：发布流程为相邻版本生成 `logos-<from>-to-<ver>-win64.bsdiff`；客户端命中当前版本的补丁时优先只下载差分补丁，还原后校验目标 SHA-256；补丁缺失、下载失败或校验不符时自动回退到完整 `logos.exe`
- **下载与安全**：支持 `.part` 断点续传、多源回退、`https→http` 重定向拒绝、流式进度事件（WebSocket/SSE `kind="update"`）、SHA-256 校验；离线模式下拒绝联网检查与下载
- **原地替换与重启**：Windows 运行中主程序通过同目录 `rename → 备份 .old → 新文件 .new → rename` 完成替换并自动重启（`--after-update=<pid>` 供新进程等待旧进程释放端口）；启动时清理残留 `.new`，`.old` 延后 20 秒删除以便回滚
- **无头模式同样可用**：`CheckUpdate` / `ApplyUpdate` 通过 `/api/invoke` 暴露，供脚本或自动化调用

### 数据与安全

- `data/db.ant`：JSON Lines 变更日志（put/del），启动重放、退出压缩快照，权限 0600；包含 sessions（含密码/密钥明文，蚁剑风格）、tunnels、services、settings、meta
- `data/run/audit.jsonl`：审计与哈希链；`data/run/raw_token.txt`：AI 接管 token（启用时写入）
- RAW 仅监听回环 + Bearer token；SSH 客户端为授权测试方便接受任意主机密钥；**所有密码/密钥均不进入审计和事件文本**
- 本项目只面向 CTF 与明确授权的靶场/评估，请勿用于未授权目标

---

## 目录结构

```text
logos/
├─ main.go                 # 桌面/无头入口（--headless/--addr/--data/--seed-demo）
├─ wails.json
├─ internal/
│  ├─ model/               # 共享数据结构（唯一契约）
│  ├─ store/               # db.ant JSON Lines 文档存储（仿蚁剑）
│  ├─ audit/               # audit.jsonl 哈希链 + 脱敏
│  ├─ api/                 # Core 方法、RAW、headless HTTP/SSE、种子数据
│  ├─ update/              # 自更新引擎（manifest/版本比较/bsdiff/下载/替换）
│  ├─ payload/             # PHP mini_* 与 Logos AES-256-GCM 客户端
│  ├─ transport/           # HTTP client + SOCKS5 拨号
│  ├─ generator/           # 一句话 / Logos Shell / tunnel.php 模板
│  ├─ tunnel/              # SOCKS5 服务端、端口转发、反向监听
│  ├─ services/            # Redis/MySQL/FTP/SSH/Memcached/Elasticsearch + 通用 TCP 探测
│  ├─ plugins/             # 插件宿主 + 内置 Python 样例
│  └─ deps/                # 第三方协议库依赖锚点
├─ frontend/
│  ├─ src/                 # index.html / main.css / main.js / assets（内嵌）
│  └─ wailsjs/             # wails build 生成的绑定（window.go.api.Core）
├─ scripts/
│  ├─ make-release.py      # 生成 manifest.json / SHA256SUMS.txt / 增量 bsdiff 补丁
│  ├─ publish-release.py   # 校验后通过草稿事务发布 GitHub Release
│  └─ test_release.py      # 发布工具自测
├─ .github/workflows/      # CI（vet/test/build）与 Release（构建+增量补丁+发布）
├─ docs/CONTRACT.md        # 并行施工接口契约（类型/方法/协议）
├─ build/bin/logos.exe     # Wails 构建产物
```

---

## 自更新与发布（CI/CD）

### 发布流程

- 推送 `v*` 标签，或手动触发 `Release` workflow（`workflow_dispatch` 填写 `version`，可选 `from_version`、`republish`）
- workflow 依次执行：复用 `CI` 门禁 → Wails 构建并注入版本号（`-ldflags "-X logos/internal/model.Version=<ver>"`）→ 下载上一版本 `manifest.json` / `logos.exe` / 历史补丁 → 用 `scripts/make-release.py` 生成 `manifest.json`、`SHA256SUMS.txt` 与新的增量补丁 → `scripts/publish-release.py` 先传草稿、逐个校验 GitHub 资产大小与 sha256 摘要后发布为 Latest
- 本地复现：

```bash
python scripts/make-release.py --version 0.1.1 --exe build/bin/logos.exe \
  --from-version 0.1.0 --from-exe prev/logos.exe \
  --prev-manifest prev/manifest.json --prev-assets-dir prev
python scripts/publish-release.py --version 0.1.1 --assets-dir out/release
```

### Manifest schema 1

```json
{
  "schema": 1,
  "generated": "2026-12-15T00:00:00Z",
  "channels": {
    "windows-amd64": {
      "app": {
        "version": "0.1.1",
        "asset": "logos.exe",
        "size": 17579520,
        "sha256": "<64 hex>",
        "patches": [
          {"from": "0.1.0", "asset": "logos-0.1.0-to-0.1.1-win64.bsdiff", "size": 123456, "sha256": "<64 hex>"}
        ]
      }
    }
  }
}
```

- 客户端严格校验 schema、资产名（拒绝路径分隔符）、SHA-256 与 `patches[].from` 唯一性；未知通道/损坏清单只报错不执行
- `patches` 由发布脚本合并历史版本并去重；客户端按当前版本（忽略 `+build` 元数据）选择补丁

---

## 已知限制与路线图

**v0.1 边界**

- 客户端只支持 PHP WebShell（`mini_*` 与 `logos`）；JSP/ASPX、蚁剑/冰蝎/哥斯拉兼容连接器留待后续
- 经 WebShell 的 HTTP 流 Mux 隧道、客户端内嵌 PTY（L1/L2）未实现；终端目前是命令块 + reverse 流式
- 服务客户端：SMB/MongoDB 只有 TCP 探测；MySQL 未接真实服务测试（单元测试覆盖 DSN/错误路径）；其余真实客户端未做真实服务集成测试
- 插件无隔离沙箱/权限强制（宿主校验 manifest + 超时）；无自定义 iframe 面板
- 桌面版 `wails build` 通过，但本轮自动化验证以 headless 模式 + API + 真实 PHP 木马端到端为主，未做桌面 WebView 内点击回归
- 文件传输无分片/断点续传（整文件 base64 读写）

**路线图**

1. **M2**：经 WebShell 的 HTTP 隧道（SOCKS5/端口转发经 `logos.php` 或 `tunnel.php` 流通道）、终端 xterm PTY、多行脚本/中断
2. **M3**：JSP/ASPX 适配器与兼容连接器（蚁剑/冰蝎/哥斯拉）以插件实现；SMB/MongoDB 客户端；文件分片与断点续传
3. **M4**：插件权限清单与沙箱、面板扩展、报告导出、稳定发布与跨平台构建

---

## 验证记录（2026-12-15）

- `go build ./...`、`go vet ./...` 通过
- `go test ./... -count=1` 全部通过（api / audit / generator / payload / plugins / services / store / transport / tunnel）
- 真实 PHP 7.3.4（`php -S`）：用生成器产出的 `logos.php` 与 `mini.php` 通过 HTTP API 跑通 Test / Exec / Mkdir / Write / Read（文本+二进制）/ List / Delete；mini 同样通过
- RAW：`health` / `exec-visible` / `file.list` 成功；错误 token 返回 401；关闭后请求返回 403 且 token 被清空
- 反向 Shell：API 启动监听 → socket 回连 → 自动创建 `rev-c1` 会话 → `WriteSession` 收到数据 → 断开后会话转 offline
- Wails：`wails build` 成功产出 `build/bin/logos.exe`（约 17.5 MB）
- 前端：`node --check frontend/src/main.js` 通过；1440/1280/1100 宽度无横向溢出

### 自更新 / 发布工具链补充（2026-12-15）

- `go test ./... -count=1` 新增 `internal/update` 全覆盖：版本比较、manifest 严格校验、BSDIFF40 还原、断点续传/镜像回退/校验失败清理、补丁失败自动回退完整包、替换与中断恢复
- 发布脚本自测：`python -m unittest scripts/test_release.py -v` 通过（manifest schema 1 + 增量补丁 + 历史补丁合并）
- 真实二进制增量更新 e2e：Wails 构建 `0.1.0` 与 `0.1.1` 两份 exe → `make-release.py` 生成 258 B 的 `logos-0.1.0-to-0.1.1-win64.bsdiff`（完整包 17.7 MB）→ 旧版 headless 调用 `CheckUpdate` 命中增量补丁 → `ApplyUpdate` 仅下载补丁、替换并自动重启 → `Bootstrap` 返回 `0.1.1`、`CheckUpdate` 返回已是最新，审计记录 `system/update` 两条
- 线上 Release 闭环：`CI` 与 `Release` workflow 均通过；`v0.1.0`、`v0.1.1` 已发布为 Latest，最新 `manifest.json` 携带 258 B 的 `0.1.0 → 0.1.1` 增量补丁；从 GitHub 下载 `v0.1.0` 可执行文件实测 `CheckUpdate` 命中补丁、`ApplyUpdate` 原地替换后重启为 `0.1.1`（SHA-256 与 manifest 一致）
