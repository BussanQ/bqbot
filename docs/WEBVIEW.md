# WebView 桌面界面

桌面入口使用 MyGo v0.11.1 的系统 WebView，macOS 上为 WKWebView。前端资源通过 Go `embed` 打包，由 `mygo.SetFrontend` 提供，不需要 Node 开发服务器、网络字体或 CDN。`go run .` 和 `go build -o build/bqbot .` 即可运行和构建；`bqbot serve` 与 `bqbot mcp` 入口不变。

浏览器、iOS 和 Android 共用本目录的聊天与模型设置页面，由配对网关提供接口。连接和构建方法见[多端访问指南](REMOTE.md)。

## 文件与数据流

- `web/index.html`：页面骨架、语义标签和内容安全策略。
- `web/start.js` 先恢复主题。桌面端直接进入聊天，浏览器和手机在配对或恢复会话成功后才加载聊天界面和渲染库。
- `web/webview-compat.js` 为缺少原生弹窗或 `inert` 的 WebView 处理遮罩、键盘焦点和关闭后的焦点恢复。
- `web/style.css`：浅色 / 深色主题、布局、窄窗口适配和减少动画偏好。
- `web/app.js`：会话导航、消息渲染、草稿、图片、审批和管理表单。
- `web/agents.js`：Agent 接入列表、模型筛选、思考强度和追加指令的可用条件。
- `web/tools.js`：MCP、Composio、自动任务、运行历史与 webhook 设置表单。
- `web/computer.js`、`web/voice.js`、`web/team.js`、`web/remote.js`：电脑预览与控制、语音与听写、团队分享和远程配对。
- `webgo/computer.go`、`webgo/voice.go`、`webgo/team.go`、`webgo/remote.go`：这些功能的封闭命令桥接；团队导出使用原生保存对话框。
- `web/markdown.js` 和 `web/chat-math.js` 在单聊、群聊里排版 Markdown、静态 HTML 和 LaTeX 公式。宽表格与长公式可以横向滚动。HTML 支持文字颜色、对齐及强调，HTML 代码块可同时预览和展开源码。
- `web/chat-media.js` 展示图片和文件。点击图片可放大，外链图片在点击加载后获取。同一条消息里的 Markdown 或 HTML 可以按文件名引用随附图片。Markdown 与 HTML 文件支持就地预览，较长文件显示前 192 KiB，保存时保留全部内容。
- Markdown、HTML 解析和公式排版依赖随 WebView 离线打包。`scripts/chat-format/build.mjs` 在构建时生成 HTML 实体解码表和 Markdown 转义表，减少 WebKit 启动时的字符串处理。升级版本时在 `scripts/chat-format/` 运行 `npm ci` 和 `npm run build`，核对依赖初始化代码和表结构，再同步更新 `web/vendor/` 的构建产物与许可证。
- `webgo/desktop.go`：`Desktop.State`、显式 `Desktop.Action` 命令及文件选择、复制、外部链接操作。
- `webgo/tools.go`：`Desktop.Tools` 显式命令，连接工具与自动化管理接口。
- `webgo/window.go`：`webgo.Run` 窗口入口、前端绑定及桌面生命周期；根目录 `main.go` 负责进程与服务启动。
- `webgo/updates.go`：签名更新检查入口。
- `web/assets.go`：嵌入 `web/` 的 HTML、CSS 和 JavaScript，供 `webgo` 加载。

页面通过 `mygo.call` 调用 Go，Go 继续使用 `internal/service.Client`。服务 token 不进入网页，也不暴露通用 HTTP 代理。后台 SSE 使用现有 `app.fold` 状态归并逻辑，通过 `desktop:changed` 通知页面读取快照；快照在锁内序列化。浏览器侧合并刷新请求，按消息 ID 更新 DOM。

`webgo/chat_view.go`、`webgo/permissions_view.go`、`webgo/workspace_view.go` 中的状态归并和会话操作仍被复用，原生绘制代码暂保留用于旧测试；生产窗口不再使用 `ui.View`。

## 交互

默认伙伴 bqbot 提供内置模型和工具调用，输入区的电脑图标打开当前伙伴的电脑。Linux 工作区、实时视频和模型配置见 [工作区指南](WORKSPACE.md)。

- `Enter` 发送，`Shift+Enter` 换行；中文输入法选词时不发送。
- `⌘/Ctrl+K` 搜索，`⌘/Ctrl+N` 添加 AI 伙伴。
- 在「设置 → Agent 引擎」选择 bqbot，或在桌面端的 bqbot 单聊顶部点击伙伴头像或名称。选择提供商、填写连接名称和 API 密钥，再选择或输入模型 ID。「接口设置」可以修改协议和基础地址。「保存并使用」会让下一轮单聊、群聊里的 bqbot 使用该连接。
- 可保存多条连接，或切换回原有设置。编辑时留空会沿用已存密钥，更改接口后需填写新密钥或勾选免密连接。支持 OpenAI Chat Completions、OpenAI Responses 和 Anthropic Messages。
- API 密钥用 AES-256-GCM 加密后保存在 `~/.bqbot/providers.json`。首次保存密钥时会在同一目录生成主密钥文件 `.config.key`，macOS 和 Linux 上的文件权限为 `0600`。设置 `BQBOT_HOME` 后两个文件都放在指定目录。备份或迁移模型连接时，请一起妥善保存这两个文件。旧版连接在首次使用或保存时自动从系统凭据库迁移。
- 本机 CLI 可在「添加 AI 伙伴」选择 Agent 后填写路径并重新检测，账号登录由对应 CLI 管理。独立的 OpenAI 兼容引擎继续使用服务地址、密钥环境变量和模型。Echo 可直接离线试聊。
- 输入区显示已选模型 ID，沿用默认时显示 Agent 报告的默认模型。点击可展开当前 Agent 的模型列表和推理强度，选择后即保存。用「刷新」重新读取目录，读取失败时会提示并显示配置或内置列表。在「编辑 AI 伙伴」切换 Agent 或填写自定义模型 ID。设置适用于该伙伴，从下一轮生效。
- 忙碌时仍可发送独立任务，每个伙伴同时执行最多四项。并行回复引用各自的原消息，回复旁的停止按钮只影响该项任务。Codex 和 Pi 在可以追加纯文本时显示「追加指令」，也可用 `⌘/Ctrl+Enter` 请求追加。切换对话保留本次运行中的草稿和附件。Agent 提问时可点选建议答案或自由输入，再按「提交回答」。
- 展开回复下方的「工具与协作」可查看 CLI 和外部 MCP 工具的状态与文本输出。每次调用最多保留 8 KiB 预览，随消息保存。旧记录继续显示当时保存的活动名称。
- 主题默认跟随系统，手动选择保存在 WebView 本地存储中。
- 群聊中，输入 `@` 或点群名旁的成员列表即可点名。只有被点名的伙伴参与该轮回复，所有回复都会写入群聊共享记录。发给全群时，由负责人或决策模型安排首位成员，全体伙伴依次阅读，自行决定是否发言。
- 伙伴可以在回复开头用 `@成员` 追问同轮参与者。对方的答复会引用这条追问。每条用户消息除常规阅读和回看外，最多再安排四次定向追问。群成员列表会标出正在处理的伙伴。
- 私聊或单独点名内置 bqbot 时，它可以在需要信息时发出问题卡片。选择建议答案或填写回答，点击「提交回答」即可接着完成原任务。
- 伙伴、会话、群聊、引擎设置、人工回答、记忆和搜索继续使用现有服务校验。
- 图片通过原生文件选择器导入，保留已有数量、类型和大小限制。

## 工具与自动化

从「引擎设置 → 工具与自动化」进入：

- **MCP 工具服务器**：添加、编辑、删除 stdio / HTTP / SSE 服务器，选择可用 Bot；环境变量和请求头填写变量名映射，实际值由 Go 从进程环境读取。
- **Composio 应用连接**：保存非秘密配置、设置或移除系统凭据存储中的 API 密钥、打开授权链接、查看应用连接状态。密钥保存后不回显，状态只显示是否已配置。
- **日程与 Webhook**：创建一次性、工作日、间隔或 webhook 任务，手动运行、查看历史、删除任务；另有接收器启停和密钥轮换入口。Webhook 密钥仅在生成时显示并可复制。

这些表单通过独立的 `Desktop.Tools` 命令调用服务，不复用聊天快照传递密钥。调度、连接和持久化仍由 Go 服务负责。详细参数、接口和限制见 [阶段 4 说明](PHASE4.md)。

设置同时提供伙伴的电脑、语音、团队分享、手机访问与检查更新入口；输入区提供听写、通话和电脑按钮，回复旁可单独朗读。电脑截图默认折叠。真实 WebView 已完成这些入口操作与 Echo 对话；详细验证范围见 [验收记录](VALIDATION.md)。

## 定向验证

按改动范围选择以下命令复验：

```sh
go test ./webgo -run 'TestDesktop|TestWebFrontend' -count=1
node --test tests/markdown.test.mjs
node --test tests/client.test.mjs tests/pairing.test.mjs
node --test tests/agents.test.mjs
go build -o build/bqbot .
```

在 macOS 上可直接检查 iOS 的导航回调和连续故障保护，确认只有页面加载完成并稳定运行 30 秒后才恢复自动重试。测试向代理发送模拟通知，无需启动模拟器或触发真实崩溃。

```sh
mkdir -p build
swiftc mobile/ios/App/App/WebContentRecovery.swift tests/webview-recovery.swift -o build/webview-recovery
build/webview-recovery
```

Go 测试覆盖切换伙伴期间的发送归属、持续私聊、并行任务、旧记录合并、群聊、记忆、搜索和嵌入资源。JavaScript 测试覆盖 Markdown 渲染与转义、模型思考强度和运行中追加指令的条件。视觉检查应使用实际 MyGo WebView，检查浅深色、窄窗口、长消息、表单和提问卡片；旧 `TestChatFrames` 只生成原生 UI 的截图。
