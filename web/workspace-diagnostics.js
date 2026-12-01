import { watchWorkspace } from "./workspace.js";

export const deployHelp = `<details data-deploy hidden><summary>部署到自己的 VPS</summary>
  <p class="form-help">在 VPS 检出 bqbot，在仓库根目录运行下面的命令。Compose 文件位于 workspace/compose.yaml。通过 HTTPS 反向代理转发到本机 TCP 18443，并在 VPS 防火墙放行 UDP 18444。</p>
  <pre>export BQBOT_WORKSPACE_TOKEN="$(openssl rand -hex 32)"
export BQBOT_ICE_HOST=你的公网或VPN的IPv4地址
export BQBOT_MEDIA_BIND_ADDR=0.0.0.0
./workspace/build.sh
docker compose -f workspace/compose.yaml up -d --build</pre>
  <p class="form-help">在运行 bqbot 的设备上安全设置相同的令牌，将变量名填入连接配置。保管该令牌以便重启部署。</p>
  <button type="button" class="secondary" data-copy-compose>复制 Compose 配置</button></details>`;

export function diagnoseWorkspace(bot, { openDialog, body, call, active }) {
  openDialog("工作区连接诊断", `<dl class="workspace-diagnostics" role="status">
    <dt>Bridge 鉴权</dt><dd data-auth>正在检测…</dd>
    <dt>桌面截图</dt><dd data-screenshot>等待鉴权…</dd>
    <dt>实时媒体 UDP</dt><dd data-media>等待鉴权…</dd></dl>
    <video muted autoplay playsinline hidden></video>`);
  const root = body(), video = root.querySelector("video");
  const show = (key, message) => { if (active() && video.isConnected) root.querySelector(`[data-${key}]`).textContent = message; };
  const labels = { passed: "通过", failed: "失败", skipped: "跳过" };
  let closed = false, stop;
  async function check() {
    let probe;
    try { probe = await call("workspace-diagnostics", { bot_id: bot }); }
    catch (error) { show("auth", error.message); show("screenshot", "未检测"); show("media", "未检测"); return; }
    if (closed || !active() || !video.isConnected) return;
    for (const key of ["auth", "screenshot"]) show(key, `${labels[probe[key].state]} · ${probe[key].detail}`);
    if (probe.auth.state !== "passed") { show("media", "跳过 · 待 Bridge 鉴权通过"); return; }
    show("media", "正在等待此设备收到视频首帧…");
    stop = watchWorkspace(video, call, bot, () => {
      show("media", `通过 · 此设备已收到 ${video.videoWidth} × ${video.videoHeight} 视频帧`);
      stop?.();
    }, (reason) => show("media", `失败 · ${reason}。请核对 BQBOT_ICE_HOST、UDP 端口映射和防火墙。`));
  }
  check();
  return () => { closed = true; return stop?.(); };
}
