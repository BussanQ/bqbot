# Web、iOS 和 Android 客户端

三个客户端共用 `web/` 中的页面和 Go 配对网关。Agent 及模型调用运行在 Mac 或服务器上。浏览器直接打开网关的 HTTPS 地址。iOS 和 Android 通过 Capacitor 加载随应用打包的页面，首次连接时可直接扫描桌面的配对二维码。

## 连接后端

1. 让手机和 Mac 接入同一局域网。在桌面「设置 → 远程访问」中，从「局域网直连」选项里选择手机能访问的网卡地址，点击「开启远程访问」。网关使用 HTTPS，只绑定所选 IP，默认端口为 8801。
2. 在 Mac 点击「配对手机」。在 iOS 或 Android 的 bqbot App 点「扫码连接」，对准 Mac 屏幕上的二维码。首次使用时允许相机和本地网络权限。
3. 相机不可用时，在 Mac 点击「复制配对信息」，在手机「手动连接」里粘贴并点「连接」。配对后可访问整个聊天工作区，以及管理模型提供商。

**扫码与主机身份。** 二维码包含主机地址、一次性配对码和主机签发公钥的 SHA-256 指纹。手机在发送配对码前验证公钥指纹、证书链和主机地址。配对成功后，手机安全保存地址、公钥指纹和设备凭据，后续连接继续校验。主机在数据目录的 `remote-tls/` 下按 IP 保存签发密钥。同一 IP 重启网关时可以更换服务端证书。换 IP 或重新生成签发密钥后，在手机上重新扫码。

**从家里的 Wi-Fi 切到 4G/5G。** 电脑保持联网、唤醒并开启远程访问。手机优先尝试原局域网地址，连不上就用内置 Tailcat 访问同一个聊天网关。回到家后会重新探测局域网。手机和电脑只需安装 bqbot，无需 Tailscale 账号、VPN 配置或路由器端口映射。

首次配对通过已验证的 HTTPS 连接把 Tailcat 地址交给手机。它含有隧道共享密钥，与原主机地址、公钥指纹和设备令牌一起保存在 iOS 钥匙串或 Android Keystore 保护的存储中。跨网请求仍验证原主机证书和设备令牌，撤销配对对两条路径同时生效。升级前已扫码配对的手机在家打开一次新版 App，可用已有凭据取得跨网地址。

跨网建连时，两端先联系 Tailcat 公共 DERP 节点，随后尝试 UDP 直连。直连失败时，DERP 转发 WireGuard 加密流量。公共节点限速，按尽力而为的方式提供服务。电脑睡眠、离线或两端无法接入引导节点时，手机需要等连接恢复。[Tailcat 官方连接说明](https://github.com/tailscale/tailcat#tailcat)

**浏览器和十位数字码。** 浏览器打开网关地址，在 Mac 配对窗口展开「浏览器或手动输入」获取十位码。使用私有局域网证书时，浏览器需要先信任该证书。可从桌面远程访问设置「导出浏览器用证书」。手机 App 手动输入十位码时，可使用系统已信任的 HTTPS 地址，或此前扫码绑定过的主机。[Apple 浏览器证书信任说明](https://support.apple.com/zh-cn/102390)

已有 HTTPS 域名或 Tailscale Serve 时，在连接方式里选择「HTTPS 反向代理」。代理应保留原始 Host，转发到 `127.0.0.1:8801`。已登录 Tailscale 的主机可执行：

```sh
tailscale serve --bg http://127.0.0.1:8801
```

在无桌面的主机上，可以用命令行启用相同网关。先运行 `bqbot serve`，再在另一终端执行以下命令，将地址换成实际值。

```sh
bqbot web enable https://192.168.1.10:8801
# 使用现有代理时改用 bqbot web enable --proxy https://chat.example.com
bqbot web pair
bqbot web status
```

`bqbot web pair` 生成工作区配对码。配对码五分钟内有效，单次使用，连续五次错误后失效。iOS 和 Android App 配对后长期有效，在手机选择「断开设备」或在 Mac 撤销后失效。浏览器 Cookie 会话有效期为 24 小时。运行 `bqbot web revoke` 可撤销所有配对，`bqbot web disable` 可关闭网关。设备凭据的哈希、主机标识和浏览器会话的到期时间保存在主机的 `~/.bqbot/remote-tls/paired-devices.json`（设置 `BQBOT_HOME` 时位于对应数据目录）。重启服务后重新开启相同地址和信任方式的网关，有效期内的设备可直接重连。升级前已持久化的手机在旧凭据有效时首次重连会自动转为长期配对。局域网默认监听 8801。Tailcat 隧道只接收带设备令牌的聊天网关请求。

## 聊天与设置

客户端复用桌面的伙伴和群聊列表、消息编辑器、Markdown、静态 HTML、公式和附件预览。可以回复或引用消息、选择图片或文件、停止生成，并在可访问的群聊里 @ 成员。窄屏左上角的按钮打开会话列表。单聊标题右侧的齿轮打开伙伴配置，可修改名称、头像、角色、Agent、模型和思考强度。客户端先显示最近 200 条消息，到顶部可加载更早的记录。每项任务的流式回复可单独停止。客户端前台每 1.5 秒刷新当前会话和生成中的回复，内容相同时网关返回 HTTP 304。

已配对的设备可以在设置里新增、替换、切换和移除连接。提供商配置的更改对整个工作区生效。密钥由 Go 服务加密到主机的 bqbot 数据目录，读取配置时只返回是否已保存密钥。需要人工回答或接管浏览器时在桌面端处理。本机电脑控制、语音和设备授权也由桌面处理。

## 构建移动端

使用项目 go.mod 指定的 Go 版本及 Node.js 22 或更新版本。iOS 使用 Xcode，Android 使用 JDK 21、Android SDK 36 和 NDK r27c（或 gomobile 支持的更新版本）。首次检出项目或修改共享页面之后运行：

```sh
cd mobile
npm ci
npm run sync
```

`npm run ios` 打开 Xcode 工程，可选择模拟器或已配置签名的设备。Android 用 `npm run android` 打开 Android Studio，也可以直接构建调试 APK：

```sh
npm run transport:android
cd android
./gradlew assembleDebug
```

iOS 模拟器的命令行构建可在 `mobile/` 目录运行：

```sh
npm run transport:ios
xcodebuild -project ios/App/App.xcodeproj -scheme App -destination 'generic/platform=iOS Simulator' build
```

`npm run sync` 将共享页面和离线渲染资源复制到原生工程。Web 端由 Go 直接嵌入同一批源文件，运行 `go build -o build/bqbot .` 即可更新。浏览器使用同源 HttpOnly Cookie，iOS 和 Android 将同一份 Go 网络库编入安装包，共享局域网优先、Tailcat 回退及证书验证逻辑。
