# Logos 问题定位与单 Shell 扩展方案（计划报告）

- 日期：2026-12-15
- 状态：**P0 已实施（窗口拖拽、右键菜单/备注、cmd_get 升级与命令桥、扩展面板与组件自定义、TTY 检测/固化），见 README 与 docs/CONTRACT.md §10**
- 范围：窗口拖动、右键菜单与 Shell 备注、`cmd_get` 文件能力与升级、单 Shell 扩展操作面板（参考 PivotHub）

---

## 1. 结论速览

| # | 现象 | 根因定位 | 方案摘要 | 优先级 |
|---|---|---|---|---|
| 1 | 应用窗口无法拖动 | `main.go:135` 使用 `Frameless: true`，但前端 `.topbar` 未设置 Wails 拖拽区域，CSS 中没有任何 `--wails-draggable` / `app-region` 规则 | 顶栏设为 `--wails-draggable: drag`，按钮/输入区设为 `no-drag`；补双击最大化 | P0 |
| 2 | 右键弹出浏览器菜单，Shell 无法右键操作/改名/备注 | 前端未注册 `contextmenu` 处理；`main.js` 中会话树只有左键 `onTreeClick`；`model.Session` 没有备注字段 | 全局接管应用区域右键（输入框保留原生菜单），新增自定义菜单与 `Note` 字段、`PatchSession` 接口 | P0 |
| 3 | `cmd_get` 目录加载失败：`仅支持命令执行，暂不支持文件列表` | `internal/payload/adapter.go` 的 `cmdAdapter` 只实现 `Exec`，其余文件方法统一返回 `errFilesUnsupported`；前端选中即自动拉目录 | ① 增加「一键升级 Shell」（经命令通道写 Logos/mini 马并验证切换）为主路径；② 可选「命令通道文件桥」降级支持文件操作；③ 前端按能力展示引导而不是直接报「目录加载失败」 | P0 |
| 4 | 单个 Shell 缺少扩展功能面板 | 当前能力分散在顶栏按钮与各工作区页签中，没有以「当前 Shell」为中心的统一面板 | 新增右侧「Shell 扩展面板」（抽屉/可折叠侧栏），聚合概况、升级、TTY 固化、信息收集、隧道、快捷命令、备注等；能力分层实现 | P0 骨架 / P1 增强 |

---

## 2. 问题定位详情

### 2.1 应用窗口无法拖动

**现状证据**

- `main.go:129-137`：桌面窗口 `Frameless: true`，没有系统标题栏。
- `frontend/src/index.html:13-35`：自绘 `.topbar` 与右上角 `win-controls`（最小化/最大化/关闭）。
- `frontend/src/main.css:48`：`.topbar` 只有 flex 布局与背景，没有拖拽相关样式。
- 全仓库 `frontend/src` 中检索不到 `wails-draggable`、`app-region`。
- Wails 仅在 `initRuntimeChrome()`（`main.js:3377`）绑定了三个窗口按钮事件，未声明可拖拽区域。

**结论**：无边框窗口没有可拖动区域，属于确定性问题。

**方案**

1. `.topbar` 增加 `--wails-draggable: drag`（Wails v2 识别的 CSS 变量；可选兼容 `-webkit-app-region: drag`）。
2. 顶栏内的可交互元素显式排除拖拽：
   - `.top-actions`、`.win-controls`、`.win-btn`、`button`、`input`、`select` 等设置 `--wails-draggable: no-drag`。
   - 避免误拖导致按钮点不到。
3. 双击顶栏空白处触发 `WindowToggleMaximise`（与原生标题栏一致；可用 `runtime.WindowToggleMaximise`，存在时启用，无头模式跳过）。
4. 无头模式（`--headless`）不注入任何平台相关逻辑，保持浏览器访问体验不变。

**验证**：桌面版（Windows）实机拖动、最大化/还原、拖动后点击顶栏按钮；无头模式页面无异常。

> 待确认：这里按「整个应用窗口拖动」理解。若你指的是会话树节点拖拽排序 / 侧栏宽度拖拽，请告知，我会补充 `session.group/order` 拖拽与分栏 resizer 方案。

---

### 2.2 右键菜单、Shell 改名与备注

**现状证据**

- `frontend/src/main.js` 全局没有任何 `contextmenu` 监听（`contextmenu` 只存在于内嵌 xterm 库文件中），因此 WebView2 会弹出浏览器默认菜单。
- `onTreeClick`（`main.js:871`）只处理左键点击选择；会话树节点没有 `dblclick`/右键处理。
- `model.Session`（`internal/model/types.go:74-92`）字段为 `ID/Name/URL/Lang/Kind/Payload/Param/Password/Encode/Headers/Proxy/Group/State/Capabilities/CreatedAt/UpdatedAt/Extra`，**没有备注字段**（`types.go:43` 的 `Note` 是 `UpdateStatus.Note`，与会话无关）。
- 已有分组能力仅为 `Group` 字符串，`renderTree()`（`main.js:731`）按 `group` 分组渲染；没有改名分组、移动分组的界面。
- 文件树、终端输出块、标签等区域同样没有右键菜单。

**方案**

**A. 全局右键接管**

- 在 `wireStatic()` 注册 `document.addEventListener('contextmenu', handler)`：
  - 输入类元素（`input`、`textarea`、`[contenteditable]`）与模态输入框：**保留原生菜单**，保证复制/粘贴可用。
  - 应用其余区域：`preventDefault()`，关闭已有菜单后按目标类型打开自定义菜单。
- 自定义菜单做成单例（HTML 容器 + JS 渲染），支持：
  - 点击外部、`Esc`、滚动、窗口失焦时关闭；
  - 自动视口翻转，不出界；
  - 禁用态、分隔线、危险项（红色）；
  - 文案统一走 `esc()`，不拼接未转义内容。
- 菜单项动作统一复用已有 `rpc` / toast / askModal，不新开一套交互。

**B. 右键动作矩阵**

| 目标 | 菜单项 |
|---|---|
| 会话树节点（webshell / reverse） | 设为当前、重命名、编辑备注、编辑连接、移动/修改分组、测试连接、复制地址、复制名称、打开扩展面板、升级 Shell（仅 `cmd_*`）、建隧道、删除 |
| 会话分组标题 | 重命名分组（批量更新组内会话 `group`）、折叠/展开（后续）、新建连接到此分组 |
| 文件树 / 文件表格行 | 打开/编辑、下载、复制路径、重命名、删除、新建目录、刷新 |
| 终端命令块 / 输出 | 复制命令、复制输出、复制命令+输出、重跑（已有按钮逻辑复用） |
| 隧道节点 | 打开隧道页签、复制监听地址、停止 |
| 页面空白（顶栏、终端空白） | 仅屏蔽浏览器默认菜单；不弹菜单或只提供「复制/粘贴」上下文项 |

**C. 备注与改名**

- `model.Session` 增加 `Note string \`json:"note,omitempty"\``（向后兼容旧 `db.ant`；`omitempty` 不影响已有数据）。
- 新增 `Core.PatchSession(id string, patch model.SessionPatch) (model.Session, error)`：
  - 仅允许修改 `Name`、`Group`、`Note`（白名单），避免整对象保存时覆盖密码/URL 等字段；同时写 `UpdatedAt`。
  - 写审计 `session.patch`（只记录变更字段名与摘要，不记录密码）。
- 展示：
  - 会话树节点在名称下方/悬停 title 显示备注（过长截断，title 展示全文）；
  - 会话头部 `sh-meta` 增加可点击备注文本（空则显示「添加备注」引导）；
  - 备注在时间线/导出中按现有会话字段带出。
- 重命名/备注弹窗复用 `askModal`；备注建议支持多行（当前 `askModal` 是单行 input，需要扩一个 `multiline` 选项或单独小弹窗）。
- 编辑连接弹窗（`#connModal`）增加「备注」字段，与右键编辑备注同源。

**改动点预估**：`model/types.go`、`api/sessions.go`、`frontend/src/main.js`（contextmenu、树渲染、头部、wireStatic）、`frontend/src/index.html`（菜单容器、备注输入）、`frontend/src/main.css`（菜单样式）；`wails build` 重新生成绑定（无头模式走反射分发，无需额外注册）。

---

### 2.3 `cmd_get` / `cmd_post` 文件列表失败与升级

**现状证据**

- `internal/payload/adapter.go:162-211`：`cmdAdapter` 的 `Capabilities()` 只有 `["exec"]`；`List/Read/Write/Delete/Mkdir/Rename` 全部返回 `errFilesUnsupported(a.id, op)`，错误文案为 `payload: %s 仅支持命令执行，暂不支持%s`。
- `internal/payload/cmd.go:30-92`：`cmdExec` 只构造 GET 查询串或 POST 表单，把整个响应体当 stdout；**退出码固定为 -1**。
- `internal/api/detect.go:152-155`：`cmd_get` / `cmd_post` 识别成功后能力固定为 `["exec"]`。
- `internal/api/files.go`：所有文件 API 直接调 `Client.List/Read/...`，适配器不支持即原样报错。
- 前端 `selectSession()` 每次切换都会 `loadFilesForCurrent(true, { fallbackDot: true })`；`renderFiles()` 在 `state.filesErr` 时直接渲染「目录加载失败 + 原始错误」（`main.js:1651`）。所以会话一选中就出现该报错。

**方案：三条线配合，优先「一键升级」**

#### 2.3.1 P0：能力感知的 UI 降级

- 前端在调用 `ListFiles` 前检查当前会话 `capabilities` 是否含 `file`：
  - 不含 `file`：不发起请求，文件区直接显示说明卡片：「当前 Shell 为纯命令执行壳（`cmd_get`），暂不支持文件列表」，提供两个按钮：
    1. **升级为 Logos Shell（推荐）** → 打开升级弹窗；
    2. **启用命令通道文件能力** → 切换命令桥（若已实现）。
  - 含 `file` 但请求失败：仍显示错误，但附带「重试 / 查看诊断」。
- 文件页签、侧栏文件区、文件页签工具栏在无文件能力时同步禁用上传/新建目录等按钮并提示升级。
- 避免把后端的「仅支持命令执行」文案暴露成「目录加载失败」。

#### 2.3.2 P0：一键升级 Shell（核心需求）

**目标**：把只会执行命令的 `cmd_get`/`cmd_post` 会话，经其命令通道在目标可访问目录写入生成器产出的功能更完整 Shell，验证可用后原地切换会话协议进入文件/扩展能力。

**接口**

```go
type UpgradeSessionRequest struct {
    SessionID string `json:"sessionId"`
    Target    string `json:"target"`    // logos（默认） | mini_raw | mini_base64 | mini_obf
    Password  string `json:"password"`  // target=logos 时使用；为空则服务端随机生成
    Filename  string `json:"filename"`  // 为空则随机 logos_<6hex>.php
    TargetDir string `json:"targetDir"` // 可选：用户指定目标绝对目录
    TargetURL string `json:"targetUrl"` // 可选：用户指定新 Shell 的 URL（含文件名）
}

type UpgradeStep struct {
    Stage   string `json:"stage"`   // probe | generate | write | verify | switch | cleanup
    OK      bool   `json:"ok"`
    Detail  string `json:"detail"`
    LatencyMs int64 `json:"latencyMs"`
}

type UpgradeResult struct {
    OK      bool            `json:"ok"`
    Session model.Session   `json:"session"`
    Steps   []UpgradeStep   `json:"steps"`
    Message string          `json:"message,omitempty"`
}
```

- `Core.UpgradeSession(req UpgradeSessionRequest) (UpgradeResult, error)`
- 升级成功后会话更新内容：`Payload` 改为目标协议、`URL` 改为新 Shell 地址、`Param` 改为目标参数（logos 默认 `lgs`）、`Password` 为目标密码、`Capabilities` 更新为 `["exec","file"]`（或目标实际能力）、`Extra["upgradedFrom"]` 保留原 `payload/url/param` 以便回溯；写审计 `session.upgrade`（不记录密码）并触发 `session` 事件让前端刷新树与标题。
- `DetectSession` 不变；升级仅在既有会话上执行。

**执行流程**

1. **前置探测**
   - 用现有 `cmd_get` 通道执行无害探针（复用 `probeNonce`）确认命令通道仍可用；
   - 探测操作系统：Linux 用 `uname -s`，Windows 用 `ver` / `echo %OS%`；
   - 获取当前目录：Linux `pwd`，Windows `cd`；并记录参考。
2. **生成代码**
   - 复用 `internal/generator.Generate`：`target=logos` 需要密码（校验长度等现有规则），`mini_*` 无需密码；
   - 计算代码字节长度与内容 SHA-256（用于写入后校验），base64 编码。
3. **确定写入目录（可观测、可回退）**
   - 候选目录按顺序：
     1. 用户传入 `TargetDir`；
     2. 命令通道 `pwd` / `cd` 返回的当前目录（通常即 PHP 进程 cwd，接近当前 Shell 所在目录）；
     3. 现有会话 URL 的目录路径对应位置（仅当能推断为同目录写入时）。
   - 优先写入当前目录（与现有 Shell 同目录，最可能被 Web 服务直接访问）；文件名用随机后缀避免覆盖已有文件；若目标同名已存在，直接拒绝或换名，不覆盖（先探测文件是否存在）。
4. **经命令通道写入（分块、字节安全）**
   - Linux：
     - 分块 base64 字符串（每块约 512~1024 字符，避免 URL/命令长度限制），通过 `printf '%s' '<chunk>' >> '<tmp>'` 或 `printf '%s' '<b64>' | base64 -d > '<file>'` 写入；
     - 兼容没有 `base64` 命令时用 `printf` 的八进制转义兜底（后续增强）。
   - Windows：
     - 优先 PowerShell：`powershell -NoP -Command "[IO.File]::WriteAllBytes('<path>',[Convert]::FromBase64String('<chunk>'))"`（首次写入用 `WriteAllBytes`，追加用分块临时文件后 `Add-Content`/拼接，或每块写 `.partN` 后用 `copy /b` 合并，需实现时按实测结果定）；
     - 备选 `certutil -decode`（需要临时 b64 文本）。
   - 每一步在 `Steps` 中记录成功/失败与命令摘要（不记录完整 payload），失败立即停止并按已写文件清理（`rm` / `del`）。
   - 注意 `cmdExec` 无退出码（固定 -1），不能只看 HTTP 200；写入后用命令通道执行 `wc -c <file>` 或 Windows `certutil -hashfile <file> SHA256` 比对长度/哈希，或以最终 HTTP 握手验证为准。
5. **验证新 Shell**
   - 用目标协议构造临时 `payload.Client`（新 URL / 新 Param / 新 Password / 原代理与 Headers），调用 `Test`：
     - `logos`：AES `ping` 握手成功并返回 php/uname；
     - `mini_*`：eval 探针成功；
   - 若失败，尝试候选的 URL 映射（同目录 URL 推导失败时提示用户输入 `TargetURL`），仍失败则清理已写文件并返回详细诊断步骤，不修改原会话。
6. **切换会话**
   - 仅在验证通过后 `Patch` 会话协议字段并保持 `ID` 不变（隧道/服务关联不断裂）；
   - 前端收到事件后刷新会话，自动切换到文件页签并加载目录。
7. **审计与安全**
   - 审计摘要只写「原 payload → 目标 payload、文件名、新 URL」；密码不进入 audit/事件文本（复用现有脱敏约束）；
   - 生成密码若由服务端随机生成，至少满足 generator 校验；模态中可复制保存；
   - 默认保留原 Shell 文件（不自动删除）；「删除旧马」作为显式可选项后续再加。

**UI 入口**

- 文件区错误态/空态卡片的主按钮；
- 会话右键「升级 Shell」；
- Shell 扩展面板「能力」区的升级卡片；
- 升级弹窗展示：当前协议 → 目标协议、文件名、目标目录（可选高级项）、密码、步骤进度条（复现探测 trace 风格，类似连接检测的 `conn-trace`）、最终结果与新会话信息；失败时展示每一步诊断与「重试 / 手动填写目录与 URL」。

**测试**

- 单元/集成：复用 `internal/payload/e2e_test.go` 的 `php -S` 真环境，创建一个 GET 命令壳（`system($_GET['cmd'])`）作为源会话 → 调 `UpgradeSession`（目标 `logos` 与 `mini_raw` 各一）→ 断言步骤全成功、临时请求新 Shell `Test` 通过、原会话 ID 不变、文件列表/读取可用。
- 失败用例：只读目录、目标 URL 推导错误、写入被截断、密码错误、原命令通道失效；断言失败时不改会话且临时文件被清理。
- 前端：`node --check frontend/src/main.js`；无头模式端到端点击升级并查看文件列表。

**风险**

- 命令通道可能受 `disable_functions`、URL 长度、shell 转义、中文/空格路径影响；必须分块写 + 回读校验 + 明确失败诊断，不能只凭 HTTP 200 判断成功。
- 新 Shell 的 Web 访问路径与文件系统目录可能不一致（例如 Nginx alias / 软链 / cwd 非 Web 根目录）；因此提供「手动指定 TargetDir + TargetURL」兜底。
- `cmd_post` 表单参数编码与 GET 不同，写入命令含特殊字符时要严格转义/分块；用单一构造器统一处理。

#### 2.3.3 P1：命令通道文件桥（降级备选）

适用：目标目录不可写、不想落地新文件、权限受限但命令通道可用时，仍让文件面板可用。

- 在 `payload` 层增加 `cmdBridge` 实现（不改 `cmdAdapter` 的默认能力，避免静默改变既有语义）：
  - Linux：`List` 用 `ls -lan --time-style=+%s <dir>`，`Read` 用 `base64 <file>`，`Write` 分块 `printf ... | base64 -d > file`，`Delete` `rm -rf --`，`Mkdir` `mkdir -p --`，`Rename` `mv --`；
  - Windows：`dir /a`、`certutil -encode` / PowerShell base64、`del`/`rmdir`、`mkdir`、`move`；
  - 路径参数做 shell 转义与注入防护（单引号包裹 + 转义；Windows 用双引号并拒绝 `"` `%` `&` 等危险字符或走 PowerShell 参数）。
- 经会话 `Extra["cmdBridge"] = "1"` 启用；`Capabilities` 增加 `file:cmd` 标记，前端对这类「降级文件能力」在文件区显示角标与提示（能力弱于原生协议）。
- 命令桥只做兼容兜底，不替代 2.3.2 的协议升级；两者在扩展面板都可以一键切换/退出。

---

### 2.4 单 Shell 扩展操作面板（参考 PivotHub）

**现状**

- 现有能力已覆盖终端、文件、隧道、服务、生成器、RAW、时间线、插件，但入口分散：
  - 顶栏 `.sess-head` 的「反向 Shell / 生成 Shell / 建隧道 / 文件 / 编辑」；
  - 工作区页签 `终端 / 文件 / 隧道 / 服务`；
  - 左侧会话树 + 文件面板；
- 没有以「当前会话」为单位的统一工作台，也没有 TTY 固化、信息收集、快捷命令、备注等功能；
- 参考项目 PivotHub 的单 Shell 面板值得借鉴的内核：
  - **终端固化（TTY Upgrade）**：检测 `tty/TERM/stty` 与可用工具，按技法库升级交互 TTY 并标记状态；
  - **文件双通道**（HTTP 拉取/分片直传，本项 Logos 可后续按需借鉴）；
  - **出网探测/隧道选型/统一 Socks 入口**；
  - **信息收集/资产探测/数据库面板/提权辅助**；
  - **命令速查库**（分类、搜索、变量替换、发送到终端）；
  - **插件数据包**（纯数据插件：命令库/模板/规则，不执行代码）；
  - 所有状态写回会话/时间线，失败如实报错不伪造成功。

**方案：右侧「Shell 扩展面板」**

- **位置与形态**：工作台右侧可折叠抽屉（宽约 340px，折叠时只剩窄条图标/在会话头加「扩展」按钮），与现有左栏、主工作区三栏布局兼容；不占页签切换成本。
- **入口**：会话头「扩展」按钮、会话树右键「打开扩展面板」、快捷键（可选 `Ctrl+I`）。
- **组件可自定义**：面板头部齿轮进入「自定义扩展面板」，每个组件可单独开关、上下调整顺序，配置按用户持久化到 `Settings.ExtPanel{Order []string, Enabled map[string]bool}`；右侧面板实时响应。默认开启 会话概况 / 能力与升级 / 终端固化 / 隧道与回连 / 最近活动，**快捷命令默认关闭**（不需要可直接保持关闭）；全部关闭时展示空态与「打开组件管理」入口，可一键恢复默认。
- **内容按当前会话实时渲染**，分模块手风琴/卡片，首版聚焦与现有引擎可实现的范围：

| 模块 | 内容 | 依赖 / 来源 | 优先级 |
|---|---|---|---|
| 会话概况 | 名称、URL、payload、参数、状态、延迟、能力徽标、分组、创建时间；按钮：测试连接、复制 URL、复制配置、编辑、删除 | 现有 session 数据 + `TestSession` | P0 |
| 备注 | 多行备注查看/编辑（与 2.2 同一字段）；自动随会话保存 | `PatchSession` | P0 |
| 能力与升级 | 能力矩阵（exec/file/tty/tunnel）、`cmd_*` 升级入口、命令桥开关（P1）、升级历史 | `UpgradeSession` | P0 |
| 升级/直达操作 | 生成 Shell 并写入当前会话（复用生成器弹窗，指定当前会话）、打开文件页签、新建隧道、新建反向监听、新建服务连接 | 现有 `openGenModal/openTunModal/svc` | P0 |
| 终端固化 | ① 交互能力检测（`tty`、`echo $TERM`、`stty size`、`id`、`uname`、探测 `python3/script/socat/nc`）→ ② 技法列表（依赖工具/说明/风险）→ ③ 执行并回显判定 → ④ 成功后标记「已固化 TTY」并写入会话 `Extra["tty"]` 与时间线；支持 `Ctrl+C`?（当前终端为命令块模型，先做检测+一键升级与重跑，交互输入后续） | 新增 `DetectTTY/ApplyTTYFix`，技法库内置常量或 `data/tty_fixes/*.json` | P1 |
| 快捷命令 | 分类（信息收集 / 文件 / 网络 / 权限 / 内网服务）、搜索、变量替换（`$LHOST`/`$LPORT`/`$IP`/`$TARGET` 从会话与设置取）、点击发送到输入框或直接执行；支持用户自定义命令（本地存储/项目数据）。**默认关闭，可在组件管理里开启** | 前端静态库 + 可选 `data/snippets.json` | P1（默认关闭） |
| 信息收集 | 一键采集：`id/whoami`、`uname -a`、`pwd`、`ip addr`/`ifconfig`、`cat /etc/hosts`、`route -n`、`env`、`php -v`、`php -i | grep disable_functions/open_basedir`；结构化展示并写入时间线；不自动做攻击动作 | 会话 `Exec` | P1 |
| 隧道与回连 | 当前会话的隧道列表、状态、快捷新建 SOCKS/转发/监听、复制命令 | 现有 `tunnels` | P1 |
| 服务 | 经当前会话隧道的服务连接快捷列表与新建入口 | 现有 `services` | P1 |
| 出网探测 | 在目标执行 DNS/HTTP/TCP/ICMP 探针并给出结果（不依赖本机），用于隧道选型 | 需新增探测接口，参考 PivotHub | P2 |
| 提权辅助 | 只读采集事实 + 规则匹配建议（不自动利用），参考 PivotHub 的 PrivEsc scan | 新增规则库与接口 | P2 |
| 活动 | 当前会话相关时间线片段 | 现有 `timeline` | P1 |

- **不做 / 暂缓**：自动利用、扫描器内置二进制、数据库经会话面板、多级代理编排在首轮不纳入，避免范围膨胀；可在 P2 按 PivotHub 逐项借鉴。
- **能力驱动显隐**：面板各模块按 `session.capabilities` / `session.kind` 展示可用项（reverse 会话隐藏文件/WebShell 生成，显示原始流/输入；`cmd_*` 显示升级引导）。
- **交互一致性**：所有按钮复用现有 toast/审计/事件流；升级、TTY 展开等耗时操作显示步骤 trace，不阻塞主界面。
- **可扩展性 / 组件化**：`frontend/src` 内以模块注册表（id / 标题 / 描述 / 渲染函数）驱动面板渲染，`settings.extPanel.order` 控制顺序、`settings.extPanel.enabled` 控制显隐；新增组件只需注册表加一项，后续插件/数据包注册的组件也会自动进入组件管理列表（隐藏不卸载，核心组件不可删除）；暂不执行第三方前端代码。
- **持久化与默认值**：旧配置缺字段时自动补全；未知 id 忽略；「恢复默认」= 快捷命令关闭、其余按默认顺序显示。

---

## 3. 数据模型与接口变更清单

### 3.1 模型（`internal/model/types.go`）

- `Session` 新增：`Note string \`json:"note,omitempty"\``。
- `Settings` 新增：`ExtPanel ExtPanelConfig \`json:"extPanel"\``，其中 `ExtPanelConfig{Order []string, Enabled map[string]bool}`；保存走现有 `SaveSettings` / `Bootstrap` 下发，前端切换组件后调用保存接口并即时重绘。
- 新增 `SessionPatch`：`Name`、`Group`、`Note` 指针或带 `omitempty` 字段，用于局部更新。
- 可选：`SessionPatch` 支持 `Order int` 为后续拖拽排序预留（首轮不实现）。
- 升级相关结构：`UpgradeSessionRequest` / `UpgradeStep` / `UpgradeResult`；TTY 相关结构放 P1。

### 3.2 Core 方法（`internal/api`）

| 方法 | 说明 | 阶段 |
|---|---|---|
| `PatchSession(id string, patch model.SessionPatch) (model.Session, error)` | 修改名称/分组/备注，写审计与事件 | P0 |
| `UpgradeSession(req model.UpgradeSessionRequest) (model.UpgradeResult, error)` | 经命令通道部署并验证新 Shell，成功后切换会话协议 | P0 |
| `DetectTTY(sessionID string) (model.TTYDetectResult, error)` | 交互能力与工具探测 | P1 |
| `ApplyTTYFix(sessionID, fixID string) (model.TTYFixResult, error)` | 执行固化技法并回显判定 | P1 |
| `CollectSessionInfo(sessionID string) (model.ReconResult, error)` | 一键信息收集，聚合命令输出与时间线 | P1 |
| `ListFiles` 等现有接口 | 保持签名不变；`cmd_*` 由 UI 先做能力判断，不触发无意义报错 | P0 |

- Wails 桌面绑定需重新生成（`wails build` 会更新 `frontend/wailsjs`）；无头 `/api/invoke` 通过反射分发，新导出方法自动可用。
- RAW `/raw` 如需 AI 接管新能力，可在 P1 追加 `session.patch` / `session.upgrade` 动作并写审计（与现有动作风格一致）。

### 3.3 持久化

- `Session.Note` 随 `SaveSession` / `PatchSession` 写入 `data/db.ant`，旧日志重放兼容（未知字段忽略、空值默认）。
- TTY 状态、升级来源、命令桥开关放 `Session.Extra`，不新增集合，避免存储层大改。
- 命令库/技法库首轮可用内置数据 + 本地 JSON（`data/` 下），复用现有数据目录约定。

---

## 4. 预计改动文件

| 文件 | 改动 |
|---|---|
| `main.go` | 不需要改窗口选项（保留 `Frameless: true`）；如需设置初始位置可后续加 |
| `frontend/src/main.css` | 顶栏拖拽区域与 `no-drag`；右键菜单样式；右侧扩展面板/抽屉布局；错误升级卡片；响应式（1440/1280/1100 不横向溢出） |
| `frontend/src/index.html` | 菜单容器、扩展面板骨架、升级弹窗/步骤 trace、备注字段、生成器与连接弹窗补充项 |
| `frontend/src/main.js` | 全局 contextmenu + 动作分发；`PatchSession` 调用与备注渲染；能力感知的文件加载与升级入口；`UpgradeSession` 弹窗与进度；扩展面板模块与 TTY/快捷命令等；窗口拖拽双击 |
| `frontend/wailsjs/go/api/Core.js`、`Core.d.ts`、`models.ts` | `wails build` 重新生成（不要手改） |
| `internal/model/types.go` | `Note`、`SessionPatch`、升级/TTY/Recon 结构 |
| `internal/api/sessions.go` | `PatchSession`；升级后事件与审计；`TestSession` 兼容 `file:cmd` 能力 |
| `internal/api/upgrade.go`（新增） | 升级流程编排（探测、生成、分块写、校验、切换、清理） |
| `internal/payload/adapter.go` / `cmd.go` | 命令桥实现（P1）；保持 `cmdAdapter` 默认能力为 exec，新增可选桥接路径或新适配器 |
| `internal/api/detect.go` | 如需展示 `file:cmd` 等能力，补充能力标记（P1） |
| `internal/api/raw.go` | 可选：新 RAW 动作（P1） |
| `internal/api/*_test.go`、`internal/payload/*_test.go` | 新方法单测与真实 PHP e2e 升级链路；失败回滚用例 |
| `docs/CONTRACT.md` | 补充新 Core 方法、升级协议与 `Note` 字段契约 |

---

## 5. 实施阶段建议

### 阶段一（P0，先解决体验与阻断问题）
1. 顶栏窗口拖拽 + 双击最大化，桌面实机验证。
2. 全局右键接管 + 自定义菜单框架；会话树右键（改名、备注、测试、编辑、删除、复制等）；`Note` 字段与 `PatchSession`；输入框保留原生菜单。
3. 能力感知文件区：`cmd_*` 不再显示错误式「目录加载失败」，改为升级引导卡片。
4. `UpgradeSession` 后端流程 + 升级弹窗（Logos / mini 目标、步骤 trace、成功切换、失败回滚）；真实 PHP 端到端测试。
5. 右侧扩展面板骨架：会话概况、备注、能力与升级、快捷直达（文件/隧道/反向/服务/生成器）。

### 阶段二（P1，对齐 PivotHub 的高价值能力）
1. 命令通道文件桥（可选开启、能力标记、注入防护与测试）。
2. 终端固化检测与技法库、执行回显判定、会话状态标记与时间线。
3. 信息收集一键面板与快捷命令库（分类、搜索、变量替换、发送到终端）。
4. 会话活动片段、分组改名/移动分组、生成器写入当前会话流程整合。

### 阶段三（P2，按需扩展）
- 出网探测与隧道推荐、提权只读扫描/规则建议、数据插件式命令库/技法包、数据库经会话面板、文件传输增强（HTTP 拉取/分片上传）等；每项单独评估，不一次性铺开。

---

## 6. 测试与验收标准

### 桌面端（Windows WebView2）
- 拖动顶栏可移动窗口；拖到按钮上不触发拖动；点击最小化/最大化/关闭正常；双击顶栏切换最大化。
- 应用区域右键出现 Logos 自定义菜单、不出现浏览器菜单；输入框/文本域右键仍是系统编辑菜单；菜单在窗口边缘不溢出；`Esc`/点空白关闭。
- 会话右键改名、编辑备注后刷新树与头部立即生效；重启应用后备注仍在（`db.ant` 持久化）；审计新增 `session.patch`。
- 无头模式（`--headless`）不显示窗口控制按钮、不出现动态拖拽副作用。

### `cmd_get` 升级与文件
- 在 `php -S` 环境中，用 GET 命令壳（`system($_GET['cmd'])`）创建会话：选中后不出现裸报错「目录加载失败」，显示升级引导。
- 点击升级为 Logos：步骤 trace 逐步成功；会话协议/URL/参数/密码/能力更新；文件页签可列目录、读、写、重命名、删除；原会话 ID 与关联隧道不变；重启后配置仍在。
- 升级为 mini_raw/mini_base64/mini_obf 同样通过。
- 失败路径：目标目录只读、目标 URL 错误、命令通道断开时给出具体步骤诊断，会话保持原状态、临时文件清理干净、不产生「假成功」。
- 若启用命令桥：在命令壳会话上文件列表/读取/写入/删除/重命名可用，并能切换到原生协议或退出桥接。

### 扩展面板
- 选中不同会话时面板内容切换；reverse 会话与 webshell 会话展示对应模块；能力不足的模块给出说明而非可点击后报错。
- 三个窗口宽度（1440 / 1280 / 1100）无横向溢出，面板折叠/展开不遮挡终端输入区。
- 阶段二模块（TTY/信息收集/快捷命令）各有单测或集成测试覆盖，命令执行均写审计与时间线。

---

## 7. 风险与待确认项

1. **窗口拖动语义**：按「移动整个桌面窗口」定位；如果你指的是侧栏拖动调宽或会话树拖拽排序，需要扩展方案（加入分栏 resizer 与 `order` 字段）。
2. **升级默认目标**：建议默认 `logos`（AES-256-GCM、完整文件能力、需密码）；若你的靶场更偏好无密码的 `mini_raw`，可把默认改为 `mini_raw`，弹窗里可切换。
3. **命令桥是否默认启用**：建议默认关闭、由用户在升级引导卡片中手动开启，避免改变 `cmd_*` 仅命令执行的既有语义与契约测试；若希望开箱即用可改为默认开启。
4. **写入路径推断**：命令通道能否准确写入 Web 可访问目录取决于目标部署；方案已设计 cwd 探测 + URL 校验 + 手动 `TargetDir/TargetURL` 兜底。
5. **敏感信息**：升级密码、原会话密码沿用现有「不进入审计/事件文本」的约束；备注是用户输入，展示时统一转义并在导出时注意不混入密钥。
6. **范围控制**：PivotHub 的扫描器、自动提权、隧道自动编排等攻击性/重能力不纳入首轮，本次先做「单 Shell 面板骨架 + 升级 + 右键/备注/拖拽」的闭环，再按阶段扩展。
