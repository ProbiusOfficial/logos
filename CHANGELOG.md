# 更新日志

## v0.1.2 — 2026-12-16

### 新增

- **Shell 扩展面板**：工作台右侧可折叠面板，含概况、能力与升级、终端固化、快捷命令、隧道与回连、最近活动。组件可开关、排序，配置保存到 `settings.extPanel`；快捷命令默认关闭。
- **WebShell 升级**：`UpgradeSession` 通过命令通道分块写入并回读校验 Logos / mini Shell，校验通过后原地切换会话协议，过程以步骤事件推送。顶栏原入口迁入扩展面板。
- **命令通道文件桥**：`SetCmdBridge` 为仅支持命令执行的小马启用 `file:cmd` 能力，通过命令通道实现列目录、读取、写入、删除、新建目录、重命名。
- **稳定 Shell**：`StabilizeSession` 将 WebShell 转为持久交互的稳定 Shell，支持反向 TCP、正向 bind、正向 HTTP 三种模式。HTTP 模式由单文件 PHP 代理复用现有 Web 端口，适用于容器只暴露 Web 端口或正向端口不可达的环境。正向连接增加 `LGS_STABLE` 握手校验。
- **真实终端**：稳定 Shell 终端改用 xterm.js，PTY 原始字节流直通，支持 ANSI 颜色/光标、Ctrl+C/Ctrl+D、方向键、Tab、粘贴；`ResizeSession` 同步目标 PTY 行列；`Screen` 恢复历史输出。
- **稳定 Shell 文件管理**：文件 API 按会话类型路由，新增 `SetStableFiles` 按会话开关，默认开启。文件帧经 PTY 带内通道发送，由 PHP 代理直接执行列目录、读取、写入、删除、新建目录、重命名；读取 256 KiB、写入 128 KiB 分块，支持二进制文件。关闭后后端直接拒绝请求且不再发送文件帧。旧代理（`agentProto < 3`）提示重新生成稳定 Shell。
- **TTY 检测与修复**：`DetectTTY` 检查 tty/TERM/工具；`ApplyTTYFix` 使用 `script -qc` 包装命令执行。
- **会话交互**：全局自定义右键菜单，支持重命名、编辑备注、移动分组；分组弹窗联想已有分组；从分组内 WebShell 创建的稳定 Shell 自动继承来源分组。
- **RAW 接口**：新增 `session.save`、`stabilize`、`session.delete`、`tunnel.delete`。
- **窗口启动**：按当前屏幕逻辑尺寸自适应并居中，上限 1320×860，最小 1000×620，适配高 DPI。

### 改进

- 顶栏精简为「扩展」「编辑」，反向 Shell、生成 WebShell、建隧道、文件等入口移入扩展面板。
- 移除底部命令输入栏，改为右上角「预输入」按钮与浮层；终端内直接输入。
- 会话树与会话头显示 Shell 类型标签：WebShell、反向 Shell、正向 Shell、正向 Shell · HTTP。
- 统一「生成 WebShell」措辞。
- 精简终端、文件区、弹窗、设置页、状态栏中的重复说明与提示文案。
- 滚动条适配主题：8 px 细滚动条，滑块颜色跟随 `--muted`，`html` 按主题设置 `color-scheme`。
- 备注编辑按钮垂直居中；移动分组弹窗支持已有分组候选。
- 稳定 Shell 不再生成伪输出流或本地命令块，控制帧不会写入终端或历史记录。

### 修复

- 无边框窗口无法拖动：顶栏增加拖拽区，按钮与输入框设为 `no-drag`，支持双击最大化。
- 重启后旧稳定 Shell 残留在线状态导致 `connection not found`：启动时将 reverse/bind 会话标为 offline，写入或调整尺寸失败时同步离线状态并提示。
- 正向 Shell 地址解析错误及连接 Web 端口误判成功：规范化主机地址，校验代理握手后才登记连接。
- Windows PHP 下 `proc_open` 管道无法非阻塞导致代理主循环卡住：子进程 stdout/stderr 改为临时文件增量轮询。
- 命令通道文件桥的 Windows 上级目录路径处理。
- 深色主题下终端滚动条显示系统默认浅色：移除冲突的 `scrollbar-width` 声明，补全 xterm 滚动条主题样式。

### 验证

- `go vet ./...`、`go test ./... -count=1`、`node --check frontend/src/main.js` 通过。
- 覆盖稳定 Shell TCP / HTTP 往返、输出帧过滤、文件开关、真实 PHP 代理集成、升级部署与握手。
- `wails build` 构建通过。
