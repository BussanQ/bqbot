import { escapeHTML as esc } from "./markdown.js";

export function createRemoteUI({ icon, bridge, openDialog, field, dialogActions, run, notify }) {
  const call = (kind, extra = {}) => bridge("Remote", { kind, ...extra });
  async function home() {
    const state = await call("state");
    const origins = state.lan_origins || [];
    const certificate = state.certificate_path ? `<details><summary>浏览器证书</summary><p class="form-help">在浏览器中打开局域网地址前，请在设备上安装并信任主机公开证书。</p><button type="button" class="secondary" data-cert>导出公开证书</button></details>` : "";
    const status = `<div class="setting-banner">
      <span class="setting-symbol">${icon("phone")}</span>
      <div><strong>${state.enabled ? esc(state.origin) : "连接手机或浏览器"}</strong>
        <span class="setting-status ${state.enabled ? "enabled" : ""}">${state.enabled ? `已开启 · 已配对 ${state.devices} 台设备` : "远程访问已关闭"}</span></div>
      ${state.enabled ? '<button type="button" class="primary" data-pair>配对手机</button>' : ""}
    </div>`;
    const setup = state.enabled
      ? `<h3>连接信息</h3>
        <div class="tool-list">
          <div class="tool-item"><div><strong>${state.certificate_path ? "局域网优先，跨网自动连接" : "HTTPS 反向代理"}</strong>
            <p class="form-help">监听地址 ${esc(state.address)}</p></div></div>
          <div class="tool-item"><div><strong>设备授权</strong><p class="form-help">撤销后，所有设备都需要重新配对。</p></div>
            <button type="button" class="secondary danger" data-revoke>撤销所有设备</button></div>
        </div>${certificate}`
      : `${field("连接方式", "connection", origins[0] || "proxy", { select: [...origins.map(url => [url, "局域网直连 · " + url]), ["proxy", "HTTPS 反向代理"]] })}<div data-proxy-field${origins.length ? " hidden" : ""}>${field("代理的 HTTPS 地址", "origin", "", { placeholder: "https://chat.example.com" })}<p class="form-help">将 HTTPS 请求转发至 127.0.0.1:8801，并保留 Host。</p></div><p class="form-help" data-lan-help${origins.length ? "" : " hidden"}>首次在同一局域网扫码。电脑保持在线，手机切到移动网络后也能继续聊天。</p>`;
    openDialog("手机与远程访问", `<form class="remote-settings">${status}${setup}${dialogActions(state.enabled ? "关闭远程访问" : "开启远程访问")}</form>`, async (data) => {
      if (state.enabled) await call("disable");
      else {
        const proxy = data.get("connection") === "proxy";
        await call("enable", { origin: proxy ? data.get("origin").trim().replace(/\/$/, "") : data.get("connection"), proxy });
      }
      notify(state.enabled ? "远程访问已关闭" : "远程访问已开启");
      await home();
    });
    document.querySelector('select[name="connection"]')?.addEventListener("change", (event) => {
      const proxy = event.target.value === "proxy";
      document.querySelector("[data-proxy-field]").hidden = !proxy;
      document.querySelector("[data-lan-help]").hidden = proxy;
    });
    document.querySelector("[data-cert]")?.addEventListener("click", run(async () => { if (await call("export-cert")) notify("公开证书已导出"); }));
    document.querySelector("[data-pair]")?.addEventListener("click", run(async () => {
      const { code, origin, offer, qr } = await call("pair-workspace");
      openDialog("配对手机", `<p>打开 bqbot App，点「扫码连接」扫描下方二维码。</p><img class="pair-qr" src="data:image/png;base64,${esc(qr)}" alt="此工作区的一次性配对二维码"><p class="form-help">配对后可访问全部聊天和模型提供商。二维码五分钟内有效，限用一次。</p><div class="tool-buttons"><button type="button" class="secondary" data-copy-offer>复制配对信息</button></div><details><summary>浏览器或手动输入</summary><p>${esc(origin)}</p><p class="pair-code">${esc(code)}</p></details>`);
      document.querySelector("[data-copy-offer]")?.addEventListener("click", run(async () => {
        await bridge("Copy", offer);
        notify("配对信息已复制");
      }));
    }));
    document.querySelector("[data-revoke]")?.addEventListener("click", run(async () => { await call("revoke"); notify("已撤销所有设备和配对码"); await home(); }));
  }
  return { home };
}
