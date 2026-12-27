# 内置 bqbot 与 Linux 工作区

在新安装中打开 bqbot 就能看到默认伙伴 **bqbot**。它使用内置的流式模型客户端，可以在同一轮对话中调用获准的 MCP 工具并读取结果。升级已有工作区时会添加这位伙伴，保留已有伙伴和聊天记录。如果已经有同名伙伴，应用会沿用它。之后改名或删除也会保留。

## 接入模型

在桌面端 bqbot 单聊顶部点击伙伴头像或名称，打开模型服务设置，填写支持 Chat Completions 流式响应及 function calling 的服务地址、密钥环境变量名和模型 ID。可使用本地服务。使用官方默认地址时会读取 `OPENAI_API_KEY`，自定义服务只读取明确指定的变量。设置环境变量后需从能继承这些变量的环境启动 bqbot 服务或桌面应用。

bqbot 沿用现有对话记忆和伙伴转交。内置伙伴还会读取当前工作目录中可选的 `AGENTS.md`（最大 32 KiB）。私人对话的默认目录是 `~/.bqbot/work/<bot-id>/`，频道使用频道目录。这与 Linux 容器中的桌面文件是两个位置。

## 本机工具

内置 bqbot 引擎复用「设置 → 伙伴的电脑 → 配置 → 启用本机桌面」开关。已启用的伙伴在下一轮即可直接使用这六个工具。关闭本机桌面或改用虚拟机、Linux 工作区，后续调用即失效。仅停止 Cua 驱动不会关闭本机工具。

- `bash` 使用系统 PATH 中的 Bash，每次从当前对话的工作目录或指定的 `cwd` 启动，默认超时 60 秒，最长 300 秒。点击停止会取消命令。
- `read` 支持按行读取，`write` 创建或覆盖文本文件，`edit` 默认只替换唯一匹配的原文。读取和编辑支持最大 8 MiB 的 UTF-8 文件。
- `glob` 递归查找文件或目录，支持 `**`。例如在 `path` 填 `~/Documents`，在 `pattern` 填 `*bqEverything*`。`grep` 用正则表达式搜索文本并返回文件名和行号。单次搜索最多返回 200 条结果。

**工作目录仅用于解析相对路径。** 工具可以访问运行 bqbot 的系统账号有权访问的其他路径，包括绝对路径和 `~/`。私聊、群聊、委派和自动化任务沿用同一开关，无需逐次确认。工具输出会发给当前模型，聊天记录会保存输出预览。请只为可信的伙伴和模型开启本机桌面。

## 从桌面启动本机工作区

启动 Docker Desktop 或 Docker Engine，在伙伴的「电脑连接」中选择「本机 Docker 工作区」，勾选「启用此电脑」并保存。应用会为该伙伴创建容器，自动分配本机端口和 Bridge 凭据，等桌面就绪后打开画面。首次缺少镜像时，安装包会使用随附的构建资源生成镜像，需要联网下载 Linux 软件包。源码开发可先运行 `python3 -I scripts/prepare-workspace.py` 准备这些资源。

取消启用并保存可停止容器。再次启用会复用该伙伴的容器、浏览器配置和文件。模型服务配置只用于聊天推理，手动查看桌面无需模型密钥。

## 连接自行部署的工作区

从仓库根目录执行以下命令，需要 Go、Docker 和 Docker Compose。令牌应保存在自己的凭据管理器中，在重建工作区或启动桌面客户端时使用同一个值。

```sh
export BQBOT_WORKSPACE_TOKEN="$(openssl rand -hex 32)"
./workspace/build.sh
docker compose -p bqbot-desktop -f workspace/compose.yaml up --build -d
go run .
```

如果本机已有 `bqbot-workspace:local` 镜像，可以直接用 `docker compose -p bqbot-desktop -f workspace/compose.yaml up --no-build --pull never -d` 启动。

在 bqbot 对话输入区点电脑图标，选择「已有 Linux 工作区（Workspace Bridge）」。地址填 `http://127.0.0.1:18443`，凭据环境变量名填 `BQBOT_WORKSPACE_TOKEN`，勾选「启用此电脑」后保存。再次点电脑图标即可观看实时画面。内置 bqbot 和已有 CLI 伙伴可以调用工作区工具。OpenAI 兼容 API 和 Echo 伙伴也可以供用户打开电脑面板。

Xvnc 提供一台 1280×800 Linux 桌面。顶部的应用菜单可以启动程序，底部 Dock 提供显示桌面、浏览器、文件管理器和终端。Chromium 的配置与桌面的 `/home/agent/workspace` 分别存放在 Compose 命名卷中。运行 `docker compose -p bqbot-desktop -f workspace/compose.yaml down` 停止实例并保留数据。使用相同项目名重新启动会继续使用这两个卷。为另一位伙伴建立独立桌面时，使用不同的项目名、令牌、Bridge 和媒体端口。跨架构构建客户端可通过 `TARGETARCH=arm64` 或 `TARGETARCH=amd64` 选择工作区所在机器的架构。

## 操作桌面与浏览器

- **文件**：打开电脑面板的「文件」页签可以浏览 `/home/agent/workspace` 及其子目录。点文件夹进入目录，点「上传文件」上传到当前目录，点文件旁的「下载」选择本机保存位置。同名上传会提示重命名。自行部署的工作区需重新构建并启动新版 Bridge。
- **实时画面**使用 WebRTC 的 VP8 视频。关闭面板会结束视频会话，禁用或更换该伙伴的电脑会撤销观看连接。媒体端口不可达时，面板会提示原因并切换为截图预览。
- **接管电脑**：点画面上方的「接管电脑」，即可在实时桌面上移动鼠标、左右键点击、拖动、滚动和使用键盘组合键。点「释放接管」或按 **Shift + Esc** 返回观看；关闭面板或应用失去焦点也会释放接管。接管期间由当前用户独占输入。通过对话卡片请求接管时，发起请求的伙伴还会暂停读取画面和文件。
- **截图模式**：展开「截图与更多操作」，勾选允许单次操作后，可以点按截图、发送文字或按键。实时接管需要 WebRTC 连接。旧版远程 Bridge 请先重新运行 `./workspace/build.sh` 和上面的 Compose 构建命令。旧版本机托管工作区会在下次打开时升级并重启原容器，保留文件和浏览器配置。
- **浏览器操作**通过工作区 Chromium 的 CDP 连接执行。点「读取网页」后可选择元素、点击或填写。对于单选下拉框，选择可用项并点「选择选项」，面板会回读页面确认结果。**辅助功能**可以读取 AT-SPI 树，从列表中选择并激活桌面控件。找不到原控件时重新读取即可。
- **Agent 操作**使用既有的 `external_computer` 工具。浏览器支持 `browser_tabs`、`browser_open`、`browser_read`、`browser_click`、`browser_fill` 和 `browser_select`。选择下拉项时，传入 `browser_read` 返回的 `selector` 和选项的原始 `value`（参数名为 `option`）。GUI 支持 `gui_tree`、`gui_invoke`，以及截图、坐标、文字、按键和滚动。伙伴从当轮工具网关直接执行操作，咨询和委派也可以调用同一台电脑。

### 核验网页操作

在「浏览器与辅助功能」展开「操作后核验」，可要求网页出现指定文本、显示某个 CSS 元素或到达指定网址。Agent 可在 `browser_click`、`browser_fill`、`browser_select`、`browser_upload`、`browser_open` 中传入 `expect`。例如提交表单时使用 `{"kind":"text","value":"提交成功","timeout_ms":5000}`。操作返回当前网址、页面摘要和可见的校验提示。等待超时会返回 `unconfirmed`，此时可重新读取网页核对。浏览器只执行一次提交。动态列表重排或控件被替换时，请重新读取并选择目标。

### 从对话接管登录

需要登录或输入验证码时，伙伴可以调用 `external_request_takeover`，指定标签页和需要人工处理的事项。点击对话卡片的「打开并接管指定标签页」，直接在网页中输入凭据，完成后点击「已完成，继续任务」。伙伴会重新读取同一标签页，继续当前任务。关闭电脑面板后可以从同一张卡片再次进入。点「拒绝」或停止本轮任务会结束等待。单次请求最多等待十分钟。

### 在对话和网页之间传文件

1. 在对话输入区点附件按钮，选择 CSV、PDF 或图片等文件。桌面端每条消息最多选择 4 个附件，单个上限为 6 MiB，合计上限为 12 MiB。
2. 伙伴通过 `external_workspace_files` 的 `stage_attachment` 将选中的附件复制到工作区，再用 `browser_upload` 把返回的相对路径交给网页文件输入框。也可在电脑面板先上传到「文件」，然后在网页元素中选择文件输入框并填写工作区文件名。工作区已有同名且内容不同的文件时，需要另选名称。
3. Chromium 将下载写入工作区的 `downloads/`。伙伴使用 `list_downloads` 查找完成的文件，用 `attach_download` 将文件附在回复里。点对话中的「保存文件」即可选择本机保存位置。大于 6 MiB 的文件可从电脑面板的「文件」直接下载。

## 远程部署

在「电脑连接」选择「已有 Linux 工作区（Workspace Bridge）」，展开「部署到自己的 VPS」可以复制仓库对应的 Compose 配置。设置 VPS 对客户端可达的 IPv4 地址，把 HTTPS 反向代理指向宿主机回环的 TCP 18443，并映射及放行媒体 UDP 端口。填写 Bridge 根地址和令牌环境变量名，启用后点击「保存并诊断」。也可在电脑面板的「截图与更多操作」内重新检测。

| 检测项 | 通过条件 | 失败时检查 |
| --- | --- | --- |
| Bridge 鉴权 | 保存的令牌能访问 MCP，空凭据请求被拒绝 | 服务根地址、令牌环境变量、HTTPS 反向代理 |
| 桌面截图 | Bridge 返回可解码的桌面图像 | Xvnc、工作区启动日志 |
| 实时媒体 UDP | 当前客户端已收到并解码视频首帧 | 客户端可达的 ICE 地址、UDP 端口、VPS 防火墙 |

默认 Compose 只把 Bridge 的 TCP 18443 和 WebRTC 的 UDP 18444 发布到宿主机回环接口。Linux 工作区内部的 RFB 5901 和 CDP 9222 只监听容器回环。远程工作区可部署在 Docker 宿主机或 VPN 内。

| 配置 | 用途 |
| --- | --- |
| `BQBOT_BRIDGE_PORT`、`BQBOT_BIND_ADDR` | 选择 Bridge 的宿主机端口和绑定地址。通过 HTTPS 反向代理或者 SSH 转发到客户端回环 HTTP 后，把相应根地址填入 bqbot。 |
| `BQBOT_MEDIA_PORT`、`BQBOT_MEDIA_BIND_ADDR` | 选择 WebRTC 使用的固定 UDP 端口及宿主机绑定地址，在网络中放行这个 UDP 端口。 |
| `BQBOT_ICE_HOST` | 填客户端能直接到达的宿主机 IPv4 地址，如 VPN 地址。同机 Docker Desktop 使用默认的 `127.0.0.1`。 |

Bridge 使用 Bearer 令牌。供其他 MCP 客户端使用的 Streamable HTTP 地址是 `<Bridge 根地址>/mcp`，工具名为 `workspace_action`。给其他客户端 Bridge 令牌会直接授予其操作这台工作区的能力。bqbot 自身的 Agent 使用当轮工具连接凭证，页面只收到 WebRTC 会话描述。手机聊天配对继续使用原来的聊天权限。

此版本使用直连 IPv4 UDP，没有部署 TURN 中继。只转发 HTTP 即可继续使用 MCP 操作和截图，实时视频还需要媒体端口可达。镜像中的 Chromium 以普通用户运行并为容器兼容性关闭 Chromium 自身的 sandbox。隔离边界为该伙伴的 Linux 容器。Compose 只挂载工作区专用卷。

工作区启动后可用下列只读检查验证 RFB 截图、Chromium 标签页和 AT-SPI 应用树。

```sh
BQBOT_TEST_WORKSPACE_URL=http://127.0.0.1:18443 go test ./internal/computer -run '^TestLiveWorkspaceProtocols$' -count=1
```

内置 Agent 和持久工作区参考了 [Memoh](https://github.com/felinics/Memoh) 及其 [工作区模板](https://github.com/felinics/Memoh/tree/main/templates/workspace)。本仓库的 Bridge、Agent 循环和桌面适配器在 bqbot 中实现。
