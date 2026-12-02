# Web、iOS 和 Android 客户端

三个客户端共用 `web/` 中的页面和 Go 配对网关。Agent 及模型调用运行在 Mac 或服务器上。浏览器直接打开网关的 HTTPS 地址。iOS 和 Android 通过 Capacitor 加载随应用打包的页面，首次连接时填写同一地址。

## 连接后端

1. 让手机和 Mac 接入同一局域网。在桌面「设置 → 远程访问」中，从「局域网直连」选项里选择手机能访问的网卡地址，点击「开启远程访问」。网关使用 HTTPS，只绑定所选 IP，默认端口为 8801。
2. 首次连接这台主机的这个 IP 时，点击「导出公开证书」，通过隔空投送将 `.cer` 文件发送到自己的 iPhone。在设置中安装收到的描述文件，然后进入「通用 → 关于本机 → 证书信任设置」，为对应 IP 的「bqbot LAN」证书开启完全信任。仅传输导出的公开证书。[Apple 的证书信任说明](https://support.apple.com/zh-cn/102390)
3. 在 Mac 点击「配对新设备」，勾选允许手机访问的伙伴或群聊，再生成配对码。
4. 打开 iPhone 上的 bqbot，在「HTTPS 服务地址」填写 Mac 显示的完整地址，输入十位配对码。若系统询问本地网络权限，请允许。使用浏览器时，打开同一地址并输入配对码。

局域网证书按 IP 保存在数据目录的 `remote-tls/` 下，同一地址重新开启时沿用根证书。主机换 IP 后，选择新地址并导出对应证书。浏览器和原生客户端都需要信任网关使用的证书。Android 原生应用默认使用系统信任库，可通过系统信任的 HTTPS 代理接入。

已有 HTTPS 域名或 Tailscale Serve 时，在连接方式里选择「HTTPS 反向代理」。代理应保留原始 Host，转发到 `127.0.0.1:8801`。已登录 Tailscale 的主机可执行：

```sh
tailscale serve --bg http://127.0.0.1:8801
```

在无桌面的主机上，可以用命令行启用相同网关。先运行 `bqbot serve`，再在另一终端执行以下命令，将地址和伙伴 ID 换成实际值。

```sh
bqbot web enable https://192.168.1.10:8801
# 使用现有代理时改用 bqbot web enable --proxy https://chat.example.com
bqbot web pair --bot bqbot
bqbot web status
```

`web pair` 支持多次指定 `--bot` 或 `--room`，可加 `--threads` 和 `--providers`。配对码五分钟内有效，单次使用，连续五次错误后失效。会话有效期为 24 小时。运行 `bqbot web revoke` 可撤销所有配对，`bqbot web disable` 可关闭网关。服务重启后需要重新开启、配对。只向设备转发 8801，主服务 8799 及内部工具端口保留在本机。

## 聊天与设置

客户端复用桌面的会话列表、消息编辑器、Markdown、静态 HTML、公式和附件预览。可以回复或引用消息、选择图片或文件、停止生成，并在已授权的群聊里 @ 成员。窄屏左上角的按钮打开会话列表。客户端显示最近 200 条消息，前台每 1.5 秒刷新当前会话和生成中的回复，内容相同时网关返回 HTTP 304。

授予「管理全局模型提供商和 API 密钥」的设备可以在设置里新增、替换、切换和移除连接。此权限会影响主机上的其他会话。密钥由 Go 服务加密到主机的 bqbot 数据目录，读取配置时只返回是否已保存密钥。工具审批、本机电脑控制、语音及设备授权仍由桌面处理。

## 构建移动端

使用 Node.js 22 或更新版本。平台依赖由 Capacitor 8 决定，iOS 使用 Xcode，Android 使用 JDK 21 和 Android SDK 36。首次检出项目或修改共享页面之后运行：

```sh
cd mobile
npm ci
npm run sync
```

`npm run ios` 打开 Xcode 工程，可选择模拟器或已配置签名的设备。Android 用 `npm run android` 打开 Android Studio，也可以直接构建调试 APK：

```sh
cd android
./gradlew assembleDebug
```

iOS 模拟器的命令行构建可在 `mobile/` 目录运行：

```sh
xcodebuild -project ios/App/App.xcodeproj -scheme App -destination 'generic/platform=iOS Simulator' build
```

`npm run sync` 将共享页面和离线渲染资源复制到原生工程。Web 端由 Go 直接嵌入同一批源文件，运行 `go build -o build/bqbot .` 即可更新。浏览器使用同源 HttpOnly Cookie，移动端通过 Capacitor 原生 HTTPS 访问相同的配对、会话和提供商接口。
