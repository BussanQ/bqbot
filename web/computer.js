import { deployHelp, diagnoseWorkspace } from "./workspace-diagnostics.js";
import { bindWorkspaceFiles, workspaceFilesMarkup } from "./workspace-files.js";
import { bindDesktopInput, desktopPoint } from "./desktop-input.js";
import { bindBrowserFields, watchWorkspace, workspaceControls, workspaceCommand, showWorkspaceResult } from "./workspace.js";
import { escapeHTML as esc } from "./markdown.js";

const computerTypes = {
  host: "本机桌面",
  "local-workspace": "本机 Docker 工作区",
  workspace: "已有 Linux 工作区（Workspace Bridge）",
  vm: "已有虚拟机（Cua MCP）",
};

function computerType(config) {
  return config.managed ? "local-workspace" : config.provider || "host";
}

function computerTypeLabel(config) {
  return computerTypes[computerType(config)] || config.provider;
}

// Only the native app can request a separately authorized control session.
export function computerOverview(bots, state, icon, mobile) {
  const status = (on, label) => `<span class="setting-status ${on ? "enabled" : ""}">${label}</span>`;
  const permission = (title, allowed) => `<div class="tool-item"><strong>${title}</strong>
    ${status(allowed, allowed ? "已授权" : "未授权")}</div>`;
  const rows = bots.map(bot => {
    const c = state.assignments.find(item => item.bot_id === bot.id);
    return `<div class="tool-item"><div><strong>${esc(bot.name)}</strong>
      ${c ? `<p class="form-help">${esc(computerTypeLabel(c))}</p>` : ""}</div>
      ${status(c?.enabled, !c ? "尚未配置" : c.enabled ? "已启用" : "已关闭")}
      ${mobile && c?.enabled ? `<button type="button" class="secondary" data-phone-open="${esc(bot.id)}">打开电脑</button>` : ""}</div>`;
  });
  const p = state.permissions;
  return `<div class="setting-banner"><span class="setting-symbol">${icon("monitor")}</span>
      <div><strong>本机驱动</strong>${status(state.running, state.running ? "运行中" : state.available ? "已停止" : "不可用")}</div>
      <button type="button" class="secondary" data-refresh-computers>${icon("refresh")}刷新</button></div>
    ${p?.supported ? `<h3>系统权限</h3><div class="tool-list">
      ${permission("辅助功能", p.accessibility)}${permission("屏幕录制", p.screen_recording)}</div>` : ""}
    <h3>桌面分配</h3><div class="tool-list">${rows.join("") || '<p class="form-help">还没有伙伴。</p>'}</div>
    <p class="form-help">如需修改分配、启动驱动或授权，请在电脑上打开「设置 → 伙伴的电脑」。</p>`;
}

// Keep the last frame and all input scoped to the currently visible phone panel.
export function openPhoneComputer(panel, bot, send, back, icon) {
  panel.innerHTML = `<div class="phone-toolbar">
    <button type="button" class="secondary" data-back>返回</button><strong></strong>
    <button type="button" class="secondary" data-refresh>${icon("refresh")}刷新</button></div>
    <p class="form-help" role="status">正在连接电脑…</p>
    <form data-unlock hidden><p class="form-help">在电脑的「设置 → 伙伴的电脑」中，点击这位伙伴旁的「手机控制」，生成 8 位授权码。</p>
      <label class="form-field"><span>手机控制码</span><input name="code" inputmode="numeric" pattern="[0-9]{8}" maxlength="8" autocomplete="off" required></label>
      <button type="submit" class="primary">连接电脑</button></form>
    <div data-controls hidden>
      <div class="phone-frame"><img alt="电脑画面，轻点以点击" draggable="false"></div>
      <div class="phone-keys"><button type="button" data-zoom>放大</button>
        <button type="button" data-scroll="up">上滚</button><button type="button" data-scroll="down">下滚</button>
        <button type="button" data-key="Return">Enter</button><button type="button" data-key="Escape">Esc</button>
        <button type="button" data-key="BackSpace">退格</button></div>
      <form data-input><input aria-label="发送到电脑的文字" name="text" placeholder="输入到电脑" required autocomplete="off" autocapitalize="off"><button type="submit" class="primary">输入</button></form>
    </div>`;
  const find = selector => panel.querySelector(selector);
  find("strong").textContent = bot.name;
  const unlock = find("[data-unlock]"), controls = find("[data-controls]"), input = find("[data-input]");
  const image = find("img"), status = find("[role=status]");
  let timer, frame, version = 0, sending = false, closed = false;
  const alive = () => !closed && image.isConnected && !panel.hidden && panel.closest("dialog")?.open;
  const clear = () => {
    clearTimeout(timer);
    image.removeAttribute("src");
    frame = null;
    controls.hidden = true;
    unlock.reset();
    input.reset();
  };
  const refresh = async (action, code) => {
    if (!alive() || document.hidden || sending) return;
    // Input takes priority over an in-flight screenshot. Discard older frames.
    const current = ++version;
    clearTimeout(timer);
    sending = !!(action || code);
    if (sending) status.textContent = action ? "正在执行操作…" : "正在验证授权码…";
    try {
      if (action) {
        await send(action);
        if (!alive() || current !== version || document.hidden) return;
        sending = false;
        if (action.kind === "type" && input.elements.text.value === action.text) input.reset();
      }
      const next = await send({kind: "screenshot"}, code);
      if (!alive() || current !== version || document.hidden) return;
      if (!next.image || !["image/png","image/jpeg"].includes(next.image.mime)) throw Error("未收到电脑画面");
      frame = next;
      image.src = `data:${next.image.mime};base64,${next.image.data}`;
      controls.hidden = false;
      unlock.hidden = true;
      unlock.reset();
      status.textContent = "轻点画面操作电脑，画面每 3 秒刷新。";
      timer = setTimeout(() => refresh(), 3000);
    } catch (error) {
      if (!alive() || current !== version) return;
      clear();
      unlock.hidden = error.status !== 403;
      status.textContent = error.status === 403 && !code ? "需要电脑端授权" : error.message;
    } finally {
      if (current === version) sending = false;
    }
  };
  find("[data-back]").onclick = back;
  find("[data-refresh]").onclick = () => refresh();
  unlock.onsubmit = e => { e.preventDefault(); refresh(null, unlock.elements.code.value); };
  input.onsubmit = e => { e.preventDefault(); refresh({kind: "type", text: input.elements.text.value}); };
  controls.onclick = e => {
    if (!frame) return;
    const {width, height} = frame;
    const {key, scroll, zoom} = e.target.dataset;
    if (zoom !== undefined) {
      e.target.textContent = image.classList.toggle("zoomed") ? "缩小" : "放大";
    } else if (key) refresh({kind: "key", key});
    else if (scroll) refresh({kind: "scroll", direction: scroll, x: Math.floor(width/2), y: Math.floor(height/2)});
    else if (e.target === image) {
      const point = desktopPoint(image.getBoundingClientRect(), width, height, e.clientX, e.clientY);
      if (point) refresh({kind: "click", ...point});
    }
  };
  function visibility() {
    if (document.hidden) { version++; sending = false; clear(); }
    else if (unlock.hidden) refresh();
  }
  document.addEventListener("visibilitychange", visibility);
  refresh();
  return () => {
    closed = true;
    document.removeEventListener("visibilitychange", visibility);
    clear();
  };
}

// The panel owns its preview or video lease; remote credentials stay in Go.
export function createComputerUI({ icon, bridge, openDialog, field, dialogActions, getBots, getConversation, notify, run }) {
  const call = (kind, extra = {}) => bridge("Computer", { kind, ...extra });
  const body = () => document.getElementById("dialog-body");
  let generation = 0;
  let stopVideo, currentTakeover;
  function diagnostics(bot) {
    shutdown();
    const current = generation;
    stopVideo = diagnoseWorkspace(bot, { openDialog, body, call, active: () => current === generation });
  }
  function shutdown() { generation++; currentTakeover = null; const stop = stopVideo; stopVideo = null; return stop?.(); }
  async function home() {
    shutdown();
    const items = await call("computers") || [];
    const bots = getBots();
    const rows = bots.map(b => {
      const c = items.find(v => v.bot_id === b.id);
      return `<div class="tool-item">
        <div><strong>${esc(b.name)}</strong><p class="form-help">${c ? esc(computerTypeLabel(c)) : "尚未配置"}</p></div>
        ${c ? `<span class="setting-status ${c.enabled ? "enabled" : ""}">${c.enabled ? "已启用" : "已关闭"}</span>` : ""}
        <button type="button" class="secondary" data-config="${esc(b.id)}">配置</button>
        ${c?.enabled ? `<button type="button" class="secondary" data-preview="${esc(b.id)}">打开电脑</button><button type="button" class="secondary" data-phone-control="${esc(b.id)}">手机控制</button>` : ""}
      </div>`;
    });
    openDialog("伙伴的电脑", `<button type="button" class="setting-link" data-host>
        ${icon("monitor")}<span>本机驱动与系统权限</span>${icon("next")}
      </button>
      <h3>桌面分配</h3><p class="form-help">为伙伴启用电脑后，伙伴可在私聊和群聊中操作这台电脑。</p>
      <div class="tool-list">${rows.join("") || '<p class="form-help">先创建一位伙伴。</p>'}</div>`);
    body().onclick = run(async (e) => {
      if (e.target.closest("[data-host]")) await host();
      const config = e.target.closest("[data-config]"), preview = e.target.closest("[data-preview]");
      const phone = e.target.closest("[data-phone-control]");
      if (phone) return phoneControl(bots.find(b => b.id === phone.dataset.phoneControl));
      if (config) await edit(items.find((v) => v.bot_id === config.dataset.config) || { bot_id: config.dataset.config });
      if (preview) await panel(items.find((v) => v.bot_id === preview.dataset.preview));
    });
  }
  function phoneControl(bot) {
    openDialog("手机控制", `<h3>${esc(bot.name)}的电脑</h3>
      <p class="form-help">允许一台已配对的手机查看屏幕、点击、滚动和输入文字。请只把授权码输入自己的手机。生成新码会结束之前的手机控制。</p>
      <p class="pair-code" data-code hidden></p>
      <p class="form-help">在手机「设置 → 伙伴的电脑 → 打开电脑」输入授权码。授权码 5 分钟内有效，限用一次，连接后可操作 30 分钟。</p>
      <div class="dialog-actions"><button type="button" class="secondary" data-back>返回列表</button>
        <button type="button" class="secondary danger" data-revoke>撤销手机控制</button>
        <button type="button" class="primary" data-issue>生成授权码</button></div>`);
    const code = body().querySelector("[data-code]");
    body().closest("dialog").addEventListener("close", () => { code.textContent = ""; }, {once: true});
    body().onclick = run(async e => {
      if (e.target.closest("[data-back]")) return home();
      const button = e.target.closest("[data-issue], [data-revoke]");
      if (!button || button.disabled) return;
      const issue = button.hasAttribute("data-issue");
      button.disabled = true;
      try {
        const value = await call("phone-control", {bot_id: issue ? bot.id : ""});
        if (!code.isConnected || !code.closest("dialog").open) return;
        code.hidden = !issue;
        code.textContent = value;
        if (!issue) notify("已撤销手机控制和未使用的授权码");
      } finally { button.disabled = false; }
    });
  }
  async function host() {
    shutdown();
    const current = generation;
    const state = await call("host-status");
    if (generation !== current) return;
    const p = state.permissions || {};
    const allowed = p.accessibility && p.screen_recording;
    const permission = (key, title, description) => `<div class="tool-item">
      <div><strong>${title}</strong><p class="form-help">${description}</p></div>
      <span class="setting-status ${p[key] ? "enabled" : ""}">${p[key] ? "已授权" : "未授权"}</span>
      <button type="button" class="secondary" data-permission="${key}" aria-label="${title}设置">系统设置 ${icon("diagonal")}</button>
    </div>`;
    openDialog("本机驱动与系统权限", `
      <div class="setting-banner">
        <span class="setting-symbol">${icon("monitor")}</span>
        <div><strong>内置驱动 ${esc(state.version || "")}</strong>
          <span class="setting-status ${state.running ? "enabled" : ""}">${state.available ? "已安装" : "不可用"} · ${state.running ? "运行中" : "已停止"}</span></div>
        <button type="button" class="secondary" data-host-action="refresh">${icon("refresh")}刷新状态</button>
      </div>
      ${state.error ? `<p class="form-error" role="alert">${esc(state.error)}</p>` : ""}
      ${p.supported ? `<h3>系统权限</h3>
        <div class="tool-list">
          ${permission("accessibility", "辅助功能", "允许伙伴控制本机的鼠标和键盘。")}
          ${permission("screen_recording", "屏幕录制", "允许伙伴查看本机屏幕。")}
        </div>
        <p class="form-help">在系统设置中为 bqbot 开启两项权限，再刷新状态并启动驱动。如果系统提示退出，请重新打开 bqbot。</p>`
        : '<p class="form-help">内置本机控制目前仅支持 macOS。</p>'}
      <div class="dialog-actions">
        <button type="button" class="secondary" data-host-back>返回电脑列表</button>
        ${p.supported && !allowed ? '<button type="button" class="primary" data-host-action="permissions">请求系统权限</button>' : ""}
        ${state.running ? '<button type="button" class="secondary danger" data-host-action="stop">停止驱动</button>' : ""}
        <button type="button" class="${allowed ? "primary" : "secondary"}" data-host-action="${state.running ? "restart" : "start"}" ${!state.available || !allowed ? "disabled" : ""}>${state.running ? "重新启动驱动" : "启动驱动"}</button>
      </div>`);
    body().onclick = run(async (e) => {
      const setting = e.target.closest("[data-permission]");
      if (setting) { await call("host-settings", { permission: setting.dataset.permission }); return; }
      if (e.target.closest("[data-host-back]")) { await home(); return; }
      const action = e.target.closest("[data-host-action]");
      if (!action || action.disabled) return;
      action.disabled = true;
      try {
        const kind = action.dataset.hostAction;
        if (kind === "restart") { await call("host-stop"); await call("host-start"); }
        else if (kind !== "refresh") await call(`host-${kind}`);
        if (generation === current) await host();
      } finally { action.disabled = false; }
    });
  }
  async function edit(c) {
    shutdown();
    const legacy = c.provider === "host" && !!c.url;
    const localTools = getBots().find((bot) => bot.id === c.bot_id)?.engine === "bqbot";
    openDialog("电脑连接", `<form>${field("桌面类型", "provider", computerType(c), { select: Object.entries(computerTypes) })}${legacy ? '<label class="check-label" data-legacy><input type="checkbox" name="builtin">将旧本机 HTTP 连接改为内置驱动</label>' : ""}<div data-connection>${field("连接地址", "url", c.url || "")}${field("凭据环境变量名", "token_env", c.token_env || "")}</div><label class="check-label"><input type="checkbox" name="enabled" ${c.enabled && (c.provider !== "host" || c.host_consent) ? "checked" : ""}><span data-enable-label>启用此电脑</span></label><p class="form-help" data-host-help>控制运行 bqbot 的 Mac 当前桌面。保存后，在「本机驱动与系统权限」中授权并启动驱动。</p><p class="form-help" data-local-help>bqbot 会在本机用 Docker 为这位伙伴创建独立的 Linux 桌面。首次构建镜像可能需要几分钟。关闭会停止容器并保留文件。</p><p class="form-help" data-remote-help></p>${deployHelp}${dialogActions("保存电脑")}</form>`, async (data) => {
      const selected = data.get("provider"), managed = selected === "local-workspace";
      const provider = managed ? "workspace" : selected, builtin = provider === "host" && (!legacy || data.has("builtin"));
      const submitForm = body().querySelector("form");
      const submitButton = submitForm.querySelector("[type=submit]");
      if (managed && data.has("enabled")) submitButton.textContent = "正在启动工作区…";
      const saved = await call("save-computer", { config: { bot_id: c.bot_id, provider, ...(managed ? { managed: true } : {}), url: builtin || managed ? "" : data.get("url") || "", token_env: builtin || managed ? "" : data.get("token_env") || "", enabled: data.has("enabled"), host_consent: provider === "host" && data.has("enabled") } }).finally(() => { submitButton.textContent = "保存电脑"; });
      if (managed && saved.enabled && submitForm.isConnected && submitForm.closest("dialog")?.open) return panel(saved, true);
      if (!managed && provider === "workspace" && saved?.enabled && submitForm.isConnected && submitForm.closest("dialog")?.open) return diagnostics(saved.bot_id);
      notify("电脑配置已保存");
    });
    const root = body(), form = root.querySelector("form");
    root.onclick = run(async (event) => {
      if (!event.target.closest("[data-copy-compose]")) return;
      await bridge("Copy", await call("workspace-compose"));
      notify("已复制 workspace/compose.yaml");
    });
    const update = (event) => {
      const provider = form.elements.provider.value;
      const builtin = provider === "host" && (!legacy || form.elements.builtin.checked);
      const managed = provider === "local-workspace";
      if (event?.target === form.elements.provider && managed) form.elements.enabled.checked = true;
      root.querySelector("[data-deploy]").hidden = provider !== "workspace";
      form.querySelector("[type=submit]").textContent = provider === "workspace" && form.elements.enabled?.checked ? "保存并诊断" : "保存电脑";
      root.querySelector("[data-local-help]").hidden = !managed;
      root.querySelector("[data-connection]").hidden = builtin || managed;
      form.elements.url.disabled = builtin || managed;
      form.elements.token_env.disabled = builtin || managed;
      form.elements.url.required = !builtin && !managed;
      form.elements.token_env.required = provider === "workspace";
      form.elements.url.placeholder = provider === "workspace" ? "http://127.0.0.1:18443" : "";
      form.elements.token_env.placeholder = provider === "workspace" ? "BQBOT_WORKSPACE_TOKEN" : "";
      const hostLabel = localTools
        ? "启用本机桌面，允许伙伴查看屏幕、操作键鼠、直接执行 Bash 命令和读写本机文件，无需逐次确认"
        : "启用本机桌面，允许伙伴查看屏幕和操作键鼠";
      root.querySelector("[data-enable-label]").textContent = provider === "host" ? hostLabel : "启用此电脑";
      if (event?.target === form.elements.provider && provider === "host") form.elements.enabled.checked = c.provider === "host" && c.enabled && c.host_consent;
      root.querySelector("[data-host-help]").hidden = !builtin;
      const connectionHelp = root.querySelector("[data-remote-help]");
      connectionHelp.hidden = builtin || managed;
      if (provider === "workspace") connectionHelp.textContent = "连接已部署在本机或服务器上的 Linux 工作区。填写 Workspace Bridge 根地址和令牌环境变量名。";
      else if (provider === "vm") connectionHelp.textContent = "先启动本地或远程虚拟机，再填写其 Cua Driver 提供的 HTTP MCP 地址。";
      else if (legacy && !builtin) connectionHelp.textContent = "使用本机已有的 Cua HTTP MCP 地址连接当前桌面。";
      if (legacy) root.querySelector("[data-legacy]").hidden = provider !== "host";
    };
    form.onchange = update;
    update();
  }
  async function panel(c, ready = false, takeover = null) {
    shutdown(); const current = generation;
    if (c.managed && !ready) {
      openDialog(computerTypeLabel(c), '<p class="form-help" data-starting>正在启动伙伴的 Docker 容器…</p>');
      const progress = body().querySelector("[data-starting]");
      try {
        await call("start-workspace", { bot_id: c.bot_id });
      } catch (error) {
        if (progress.isConnected) progress.textContent = error.message;
        return;
      }
      if (current !== generation || !progress.isConnected || !progress.closest("dialog")?.open) return;
    }
    currentTakeover = takeover;
    const bot = getBots().find((b) => b.id === c.bot_id);
    const workspace = c.provider === "workspace";
    openDialog(`${bot?.name || "伙伴"}的电脑`, `<div class="computer-toolbar">
      ${workspace ? '<div class="computer-views" aria-label="电脑视图"><button type="button" class="secondary" data-view="desktop" aria-pressed="true">桌面</button><button type="button" class="secondary" data-view="files" aria-pressed="false">文件</button></div>' : ""}
      ${takeover ? '<button type="button" class="primary" data-finish-takeover disabled>已完成，继续任务</button>' : ""}
      <span class="form-help" data-computer-status role="status">正在获取画面…</span>
      ${workspace ? '<button type="button" class="secondary" data-takeover aria-pressed="false">接管电脑</button>' : ""}</div>
      <div class="computer-screen" tabindex="-1" aria-label="电脑画面"><img data-computer-frame alt="电脑截图" draggable="false" hidden>
      ${workspace ? '<video data-workspace-video muted autoplay playsinline disablepictureinpicture hidden></video>' : ""}</div>
      <details class="computer-more" ${takeover ? "hidden" : ""}><summary>截图与更多操作</summary>
      ${workspace ? '<button type="button" class="secondary" data-diagnose>检测工作区连接</button>' : ""}
      <div class="tool-buttons"><button type="button" class="secondary" data-shot>刷新截图</button>${workspace ? '<button type="button" class="secondary" data-live>连接实时画面</button>' : ""}<button type="button" class="secondary" data-capture>发送截图到当前对话</button><button type="button" class="secondary" data-key="Return">Enter</button><button type="button" class="secondary" data-key="Escape">Esc</button><button type="button" class="secondary" data-scroll="up">向上滚动</button><button type="button" class="secondary" data-scroll="down">向下滚动</button></div>
      <form data-type-form>${field("输入文字", "text", "")}${dialogActions("输入到电脑")}</form>${workspace ? workspaceControls(field) : ""}</details>${workspace ? workspaceFilesMarkup : ""}`);
    const root = body(), image = root.querySelector("[data-computer-frame]"), status = root.querySelector("[data-computer-status]");
    const video = root.querySelector("[data-workspace-video]");
    let pending = false, frame = null, live = false, liveReason = "";
    const alive = () => current === generation && image.isConnected && root.closest("dialog")?.open;
    const control = (action) => call("action", { bot_id: c.bot_id, action });
    const refresh = async () => {
      if (takeover || !alive() || pending || live || stage.hidden) return;
      pending = true;
      try {
        const next = await call("action", { bot_id: c.bot_id, action: { kind: "screenshot" } });
        if (!alive() || live) return;
        frame = next;
        if (frame.image && ["image/png", "image/jpeg"].includes(frame.image.mime)) { image.src = `data:${frame.image.mime};base64,${frame.image.data}`; image.hidden = false; }
        status.textContent = liveReason || (workspace ? "截图预览 · 每三秒刷新" : "画面每三秒刷新；点击画面可定位鼠标。");
      } catch (e) { if (alive()) status.textContent = e.message; }
      finally { pending = false; }
    };
    const poll = async () => { await refresh(); if (alive()) setTimeout(poll, 3000); };
    const stage = root.querySelector(".computer-screen"), button = root.querySelector("[data-takeover]");
    let requesting = false, unbind;
    function setControl(active) {
      stage.classList.toggle("controlled", active);
      button.textContent = active ? "释放接管" : requesting ? "取消接管" : "接管电脑";
      button.setAttribute("aria-pressed", String(active));
    }
    const startVideo = (takeover = false) => {
      stopVideo?.();
      requesting = takeover;
      setControl(false);
      if (image.src) image.hidden = false;
      live = false;
      video.hidden = true;
      liveReason = takeover ? "正在接管桌面…" : "正在连接实时画面…";
      status.textContent = liveReason;
      const streamCall = takeover ? (kind, args) => call(kind, {...args, request_id: takeover.id}) : call;
      stopVideo = watchWorkspace(video, streamCall, c.bot_id, () => {
        if (!alive()) return;
        live = true; liveReason = ""; video.hidden = false; image.hidden = true;
        status.textContent = unbind ? "已接管 · Shift + Esc 释放" : requesting ? "正在接管桌面…" : "WebRTC 实时画面";
      }, (reason) => {
        if (!alive()) return;
        live = false; video.hidden = true; liveReason = reason + (takeover ? " · 请恢复实时连接后接管" : " · 已切换到截图预览");
        requesting = false; setControl(false);
        status.textContent = liveReason; refresh();
      }, takeover ? {
        attach(send) {
          if (!alive()) return;
          const finish = root.querySelector("[data-finish-takeover]");
          if (finish) finish.disabled = false;
          unbind = bindDesktopInput(stage, video, send, () => { if (alive()) startVideo(false); });
          setControl(true); status.textContent = "已接管 · Shift + Esc 释放";
        },
        detach() {
          unbind?.(); unbind = null; requesting = false; setControl(false);
        },
      } : null);
    };
    if (workspace) {
      const files = root.querySelector(".workspace-files");
      const refreshFiles = bindWorkspaceFiles(files, (kind, path) => call(kind, { bot_id: c.bot_id, path }));
      const tabs = root.querySelector(".computer-views");
      if (takeover) tabs.hidden = true;
      tabs.onclick = (event) => {
        const tab = event.target.closest("[data-view]");
        if (!tab || tab.getAttribute("aria-pressed") === "true") return;
        const browse = tab.dataset.view === "files";
        for (const item of tabs.children) item.setAttribute("aria-pressed", String(item === tab));
        stage.hidden = browse; status.hidden = browse; button.hidden = browse;
        root.querySelector(".computer-more").hidden = browse;
        files.hidden = !browse;
        if (browse) {
          stopVideo?.(); live = false; video.hidden = true;
          refreshFiles();
        } else { startVideo(); }
      };
    }
    if (workspace) bindBrowserFields(root);
    root.onclick = run(async (e) => {
      const finish = e.target.closest("[data-finish-takeover]");
      if (finish && takeover) {
        finish.disabled = true;
        try {
          await stopVideo?.();
          await takeover.done();
          if (alive()) root.closest("dialog").close();
        } finally { finish.disabled = false; }
        return;
      }
      if (e.target.closest("[data-diagnose]")) { diagnostics(c.bot_id); return; }
      if (e.target.closest("[data-takeover]")) { startVideo(!requesting); return; }
      if (e.target.closest("[data-shot]")) {
        if (video) { stopVideo?.(); live = false; liveReason = ""; video.hidden = true; }
        await refresh();
      }
      if (e.target.closest("[data-live]")) startVideo();
      const op = e.target.closest("[data-ws]");
      if (op) {
        const command = workspaceCommand(op.dataset.ws, root);
        const result = await control(command);
        if (!alive()) return;
        if ("target" in command && root.querySelector('[name="target"]').value !== command.target) return;
        showWorkspaceResult(root, command.kind, result.text);
      }
      if (e.target.closest("[data-capture]")) {
        const conversation = getConversation?.();
        if (!conversation || conversation.bot_id !== c.bot_id || conversation.room_id || conversation.closed) throw new Error("先选择此伙伴的开放私人对话");
        await call("capture-to-chat", { bot_id: c.bot_id, thread_id: conversation.id });
        notify("截图已发送到对话");
      }
      const key = e.target.closest("[data-key]"), scroll = e.target.closest("[data-scroll]");
      if (key) await control({ kind: "key", key: key.dataset.key });
      if (scroll) await control({ kind: "scroll", direction: scroll.dataset.scroll, x: Math.floor((live ? video.videoWidth : frame?.width || 0) / 2), y: Math.floor((live ? video.videoHeight : frame?.height || 0) / 2) });
      const shown = live ? video : image;
      const width = live ? video.videoWidth : frame?.width, height = live ? video.videoHeight : frame?.height;
      if (!requesting && !live && e.target === shown && width && height) {
        const pos = desktopPoint(shown.getBoundingClientRect(), width, height, e.clientX, e.clientY);
        if (pos) await control({ kind: "click", ...pos });
      }
    });
    root.querySelector("form").onsubmit = run(async (e) => { e.preventDefault(); const input = e.target.elements.text; await control({ kind: "type", text: input.value }); input.value = ""; await refresh(); });
    if (workspace) startVideo(!!takeover);
    await poll();
  }
  async function summary(botId) {
    const c = (await call("computers") || []).find((v) => v.bot_id === botId);
    return c ? `${computerTypeLabel(c)} · ${c.enabled ? "已启用" : "已关闭"}` : "尚未配置";
  }
  async function configure(botId) {
    const items = await call("computers") || [];
    await edit(items.find((v) => v.bot_id === botId) || { bot_id: botId });
  }
  async function openFor(botId) {
    if (!botId) return home();
    const config = (await call("computers") || []).find((v) => v.bot_id === botId);
    if (config?.enabled) return panel(config);
    return edit(config || { bot_id: botId });
  }
  async function openTakeover(bot, id, done) {
    const config = await call("takeover-open", { bot_id: bot, request_id: id });
    return panel(config, true, {bot, id, done});
  }
  function syncTakeover(approvals) {
    if (currentTakeover && !approvals.some(({bot_id, request}) => bot_id === currentTakeover.bot && request.id === currentTakeover.id)) {
      shutdown();
      body().closest("dialog")?.close();
    }
  }
  return { home, shutdown, summary, configure, openFor, openTakeover, syncTakeover };
}
