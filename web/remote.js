import { escapeHTML as esc } from "./markdown.js";

export function createRemoteUI({ bridge, openDialog, field, dialogActions, getBots, getRooms, run, notify }) {
  const call = (kind, extra = {}) => bridge("Remote", { kind, ...extra });
  async function home() {
    const state = await call("state");
    const origins = state.lan_origins || [];
    const certificate = state.certificate_path ? `<p class="form-help">首次连接时，将公开证书通过隔空投送发到 iPhone。安装后，在「设置 → 通用 → 关于本机 → 证书信任设置」中信任这台主机的 bqbot LAN 证书。</p><button type="button" class="secondary" data-cert>导出公开证书</button>` : "";
    const setup = state.enabled
      ? `<p>${esc(state.origin)}</p><p class="form-help">${state.certificate_path ? "局域网 HTTPS 直连" : "HTTPS 反向代理"} · 监听 ${esc(state.address)} · 已配对 ${state.devices} 台设备</p>${certificate}<button type="button" class="secondary" data-pair>配对新设备</button><button type="button" class="secondary" data-revoke>撤销所有设备</button>`
      : `${field("连接方式", "connection", origins[0] || "proxy", { select: [...origins.map(url => [url, "局域网直连 · " + url]), ["proxy", "HTTPS 反向代理"]] })}<div data-proxy-field${origins.length ? " hidden" : ""}>${field("代理的 HTTPS 地址", "origin", "", { placeholder: "https://chat.example.com" })}<p class="form-help">将 HTTPS 请求转发至 127.0.0.1:8801，并保留 Host。</p></div><p class="form-help" data-lan-help${origins.length ? "" : " hidden"}>让手机连接同一局域网。开启后可导出主机证书，并为手机生成配对码。</p>`;
    openDialog("手机与远程访问", `<form>${setup}${dialogActions(state.enabled ? "关闭远程访问" : "开启远程访问")}</form>`, async (data) => {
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
      openDialog("授权并配对设备", `<form><p class="form-help">选择可收发消息的伙伴和群聊。配对码五分钟内有效。</p>${getBots().map((b) => `<label class="check-label"><input type="checkbox" name="bot_ids" value="${esc(b.id)}">${esc(b.name)}</label>`).join("")}${getRooms().map(r => `<label class="check-label"><input type="checkbox" name="room_ids" value="${esc(r.id)}">群聊 · ${esc(r.name)}</label>`).join("")}<label class="check-label"><input type="checkbox" name="threads">访问所选伙伴的其他单聊并新建对话</label><label class="check-label"><input type="checkbox" name="providers">管理全局模型提供商和 API 密钥</label>${dialogActions("生成配对码")}</form>`, async (data) => {
        const result = await call("pair", { bot_ids: data.getAll("bot_ids"), room_ids: data.getAll("room_ids"), threads: data.has("threads"), providers: data.has("providers") });
        openDialog("在设备上输入配对码", `<p>手机 App 的「服务地址」填写 ${esc(state.origin)}，再输入下方配对码。使用浏览器时直接打开该地址。</p><p class="pair-code">${esc(result.code)}</p><p class="form-help">五分钟后失效。连续输错五次会使当前配对码失效。</p>`);
      });
    }));
    document.querySelector("[data-revoke]")?.addEventListener("click", run(async () => { await call("revoke"); notify("已撤销所有设备和配对码"); await home(); }));
  }
  return { home };
}
