import { bindAttachmentMenu } from "./attachment-menu.js";
import { installSelectMenus } from "./select-menu.js";
import { createMentionPicker } from "./mentions.js";
import { createModelPicker } from "./model-picker.js";
import { bindProviderSettings } from "./provider-settings.js";
import { attachmentsHTML, bindChatMedia } from "./chat-media.js";
import { escapeHTML as esc, markdown } from "./markdown.js";
import { createToolsUI } from "./tools.js";
import { createRemoteUI } from "./remote.js";
import { createTeamUI } from "./team.js";
import { createVoiceUI } from "./voice.js";
import { createComputerUI } from "./computer.js";
import { agentName, bindChatFields, canSteer, chatFields, hasTools, renderAgentDirectory } from "./agents.js";

const paths = {
  file: "M6 3h8l4 4v14H6zM14 3v5h4",
  camera: "M3 7h4l2-3h6l2 3h4v13H3zM16 13a4 4 0 1 1-8 0 4 4 0 0 1 8 0",
  plus: "M12 5v14M5 12h14",
  search: "M21 21l-5-5M18 10a8 8 0 1 1-16 0 8 8 0 0 1 16 0",
  settings:
    "M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8M9 3l-1 3-3 1-2 4 2 2v4l4 3 3-1 3 1 4-3v-4l2-2-2-4-3-1-1-3z",
  sun: "M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8M12 2v2M12 20v2M2 12h2M20 12h2M5 5l1 1M18 18l1 1M5 19l1-1M18 6l1-1",
  moon: "M20 15A9 9 0 0 1 9 4 9 9 0 1 0 20 15",
  grid: "M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z",
  compose:
    "M14 4H5a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2h13a2 2 0 0 0 2-2v-9M17 3l4 4-10 10-5 1 1-5z",
  panel:
    "M4 3h16a1 1 0 0 1 1 1v16a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1M15 3v18",
  chevron: "m8 10 4 4 4-4",
  up: "M12 19V5m-6 6 6-6 6 6",
  down: "M12 5v14m-6-6 6 6 6-6",
  stop: "M6 6h12v12H6z",
  close: "m6 6 12 12M18 6 6 18",
  spark: "m12 3 2.5 6.5L21 12l-6.5 2.5L12 21l-2.5-6.5L3 12l6.5-2.5z",
  code: "m8 6-6 6 6 6m8-12 6 6-6 6m-3-15-2 18",
  pen: "m16 3 5 5-12 12H4v-5zM13 6l5 5",
  leaf: "M20 3C5 2 1 10 6 16s15 1 14-13M5 21l10-12",
  lock: "M6 10h12v11H6zM8 10V6a4 4 0 0 1 8 0v4",
  chat: "M21 11a9 8 0 0 1-9 8H7l-5 3 1-7a8 8 0 0 1-1-4 9 8 0 0 1 19 0",
  hash: "M5 9h14M4 15h14M10 3 8 21M16 3l-2 18",
  dots: "M5 12h.01M12 12h.01M19 12h.01",
  copy: "M8 8h13v13H8zM16 8V3H3v13h5",
  reply: "m10 5-7 6 7 6M4 11h8c5 0 8 3 9 8",
  folder: "M3 5h6l2 3h10v12H3z",
  memory: "M5 3h14v18H5zM9 7h6M9 11h6M9 15h4",
  pin: "m9 3 9 3-2 6 2 4-6-2-3 3-2-6zM8 16l-5 5",
  archive: "M4 8h16v13H4zM2 3h20v5H2zM9 12h6",
  user: "M12 3a4 4 0 1 0 0 8 4 4 0 0 0 0-8M4 21v-3a8 5 0 0 1 16 0v3",
  monitor: "M3 4h18v12H3zM8 20h8M12 16v4",
  sound: "M3 9h4l5-4v14l-5-4H3zM16 8a6 6 0 0 1 0 8M19 5a10 10 0 0 1 0 14",
  mic: "M12 3a3 3 0 0 0-3 3v6a3 3 0 0 0 6 0V6a3 3 0 0 0-3-3M5 11a7 7 0 0 0 14 0M12 18v3",
  users: "M9 4a3.5 3.5 0 1 0 0 7 3.5 3.5 0 0 0 0-7M2 20v-1a6 5 0 0 1 14 0v1M16 4.5a3.5 3.5 0 0 1 0 6.5M18 14a6 5 0 0 1 4 5v1",
  phone: "M7 2h10v20H7zM11 18h2",
  call: "M5 4h4l2 5-2.5 1.5a11 11 0 0 0 5 5L15 13l5 2v4a2 2 0 0 1-2 2A16 16 0 0 1 3 6a2 2 0 0 1 2-2",
  mute: "M11 5 6 9H3v6h3l5 4zM16 9l5 6M21 9l-5 6",
  attachment: "m8 13 7-7a3 3 0 0 1 4 4l-9 9a5 5 0 0 1-7-7l9-9m-6 12 8-8",
  image: "M4 4h16v16H4zM9 10a1.5 1.5 0 1 0 0-3 1.5 1.5 0 0 0 0 3M20 15l-5-5L5 20",
  refresh: "M20 11a8 8 0 1 0-2 6M20 5v6h-6",
  tool: "M14 6a4 4 0 0 0 5 5l-9 9a2 2 0 0 1-3-3l9-9a4 4 0 0 1-2-2M15 3l2 2",
  route: "M6 3a2 2 0 1 0 0 4 2 2 0 0 0 0-4M18 17a2 2 0 1 0 0 4 2 2 0 0 0 0-4M6 7v4a4 4 0 0 0 4 4h4a4 4 0 0 1 4 2",
  next: "m10 6 6 6-6 6",
  trash: "M4 7h16M10 11v6M14 11v6M6 7l1 14h10l1-14M9 7V4h6v3",
};
const icon = (name) =>
  `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="${paths[name] || paths.chat}"/></svg>`;
const $ = (id) => document.getElementById(id);
installSelectMenus();
for (const el of document.querySelectorAll("[data-icon]"))
  el.innerHTML = icon(el.dataset.icon);
const client = window.mygo ? null : import("./client.js");
const bridge = (method, ...args) => client
  ? client.then(module => module.clientCall(method, ...args))
  : window.mygo.call("Desktop." + method, ...args);
const action = (payload) => bridge("Action", payload);
let state = { bots: [], rooms: [], threads: {}, engines: [], unread: {} },
  conversationKey = "",
  showHidden = false,
  showClosed = false,
  detailsOpen = false;
const workDirs = new Map();
let refreshing = false,
  refreshAgain = false,
  refreshTimer,
  toastTimer,
  dialogGeneration = 0,
  messageSignature = "",
  navSignature = "",
  inspectorMarkup = "",
  approvalSignature = "";
let syncAgentFields;
const drafts = new Map(),
  replyDrafts = new Map(),
  imageDrafts = new Map(),
  sending = new Set();
const botByID = (id) => (state.bots || []).find((b) => b.id === id) ||
  (Object.hasOwn(state.member_names || {}, id) ? {id, name:state.member_names[id]} : undefined);
const currentBot = () => botByID(state.conversation?.bot_id || state.selected);
const currentRoom = () =>
  (state.rooms || []).find((r) => r.id === state.conversation?.room_id);
const currentMeta = () =>
  Object.values(state.threads || {})
    .flatMap((x) => x || [])
    .find((t) => t.id === state.conversation?.id);
const chatMedia = bindChatMedia({
  messages: $("messages"), pending: $("pending"), viewer: $("image-viewer"),
  findMessage: (id) => state.conversation?.messages?.find(m => m.id === id),
});
const scope = (c) => ({
  id: c.room_id || c.id,
  scope: c.room_id ? "room" : "thread",
});
const avatar = (b = {}, large = false) =>
  `<span class="avatar${large ? " large" : ""}" data-engine="${esc(b.engine || "echo")}">${esc(b.avatar || (b.engine === "bqbot" && b.name === "bqbot" ? "bq" : (b.name || "B").slice(0, 1).toUpperCase()))}</span>`;
const niceTitle = (t) =>
  t.title === "Main" ? "默认对话" : t.title || "新对话";
const time = (at) =>
  at
    ? new Date(at).toLocaleTimeString("zh-CN", {
        hour: "2-digit",
        minute: "2-digit",
      })
    : "";
function notify(text) {
  $("toast").textContent = text;
  $("toast").hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => ($("toast").hidden = true), 3500);
}
function showError(error) {
  notify(error.message || String(error));
}
function run(fn) {
  return (...args) => {
    try {
      return Promise.resolve(fn(...args)).catch(showError);
    } catch (error) {
      showError(error);
    }
  };
}
function scheduleRefresh() {
  clearTimeout(refreshTimer);
  refreshTimer = setTimeout(() => refresh().catch(showError), 75);
}
async function refresh() {
  if (refreshing) {
    refreshAgain = true;
    return;
  }
  refreshing = true;
  try {
    do {
      refreshAgain = false;
      state = await bridge("State");
      render();
      if (!client) voiceUI.onConversation(state).catch(showError);
    } while (refreshAgain);
  } finally {
    refreshing = false;
  }
}
async function mutate(payload) {
  const result = await action(payload);
  await refresh();
  return result;
}
const messageScroll = $("message-scroll");
function nearBottom(viewportHeight = messageScroll.clientHeight) {
  return messageScroll.scrollHeight - messageScroll.scrollTop - viewportHeight < 90;
}
const jumpButton = $("jump-bottom");
const compactComposer = matchMedia("(max-width: 700px), (pointer: coarse)");
let jumpHideTimer;
function hideJumpButton() {
  clearTimeout(jumpHideTimer);
  jumpButton.hidden = true;
}
function updateJumpButton() {
  clearTimeout(jumpHideTimer);
  jumpButton.hidden = nearBottom();
  if (!jumpButton.hidden && client && compactComposer.matches) {
    jumpHideTimer = setTimeout(() => {
      if (!jumpButton.matches(":focus-visible")) hideJumpButton();
    }, 1800);
  }
}
function bottom() {
  const c = state.conversation;
  messageScroll.scrollTop =
    c?.messages?.length || c?.pending?.length || c?.busy ? messageScroll.scrollHeight : 0;
  hideJumpButton();
}
function resizeDraft() {
  const draft = $("draft");
  draft.style.height = "auto";
  if (draft.value) draft.style.height = draft.scrollHeight + "px";
}

function render() {
  const c = state.conversation,
    key = c?.id || "",
    changed = key !== conversationKey;
  if (changed) {
    if (client && matchMedia("(max-width: 850px)").matches) detailsOpen = false;
    chatMedia.reset();
    mentions.close();
    closeAttachmentMenu();
    conversationKey = key;
    $("send-mode").value = "queue";
    $("draft").value = drafts.get(key) || "";
    resizeDraft();
    messageSignature = "";
    approvalSignature = "";
    $("messages").replaceChildren();
    $("approvals").replaceChildren();
  }
  renderNavigation();
  renderHeader();
  renderWelcome();
  for (const directory of document.querySelectorAll("[data-agent-directory]"))
    renderAgentDirectory(directory, state, icon);
  if ($("dialog").open) syncAgentFields?.();
  renderMessages(changed);
  renderApprovals();
  renderComposer();
  mentions.refresh();
  renderInspector();
  $("status").hidden = !state.status;
  if (state.status)
    $("status").innerHTML =
      `<span>${esc(state.status)}</span><button class="close-button" data-dismiss aria-label="关闭提示" title="关闭提示">${icon("close")}</button>`;
  $("new-thread").disabled = !currentBot() || !!c?.room_id;
  if (changed) requestAnimationFrame(bottom);
}
function renderNavigation() {
  const sig = JSON.stringify([
    state.bots,
    state.rooms,
    state.threads,
    state.unread,
    conversationKey,
    showHidden,
    showClosed,
  ]);
  if (sig === navSignature) return;
  navSignature = sig;
  const bots = [...(state.bots || [])]
    .filter((b) => showHidden || !b.hidden)
    .sort((a, b) => Number(!!b.primary) - Number(!!a.primary) || Number(!!b.pinned) - Number(!!a.pinned));
  $("bot-count").textContent = bots.length;
  $("bots").innerHTML = bots.length
    ? bots
        .map((b) => {
          const selected =
            state.conversation?.bot_id === b.id && !state.conversation?.room_id;
          const unread =
            b.unread ||
            (state.threads[b.id] || []).some((t) => state.unread[t.id] > 0);
          const threads = selected
            ? (state.threads[b.id] || []).filter((t) => !t.room_id && (showClosed || !t.closed))
            : [];
          return `<button class="agent-row ${selected ? "selected" : ""}" data-select="${esc(b.id)}" aria-current="${selected ? "page" : "false"}">${avatar(b)}<span class="agent-label"><span class="agent-name">${esc(b.name)}${b.pinned ? " ·" : ""}</span><span class="agent-meta">${b.primary ? "主 Bot · " : ""}${esc(agentName(b.engine))}${b.hidden ? " · 已隐藏" : ""}</span></span>${unread ? '<span class="nav-dot" aria-label="未读"></span>' : ""}</button>${threads.length > 1 ? threads.map((t) => `<button class="thread-row ${conversationKey === t.id ? "active" : ""}" data-select="${esc(t.id)}">${icon(t.closed ? "archive" : "chat")}${esc(niceTitle(t))}${t.asker_id ? " ↗" : ""}</button>`).join("") : ""}`;
        })
        .join("")
    : '<p class="nav-empty">添加一位伙伴，<br>开启你的第一段对话。</p>';
  $("rooms").innerHTML =
    (state.rooms || [])
      .map(
        (r) =>
          `<button class="room-row ${state.conversation?.room_id === r.id ? "selected" : ""}" data-room="${esc(r.id)}">${icon("hash")}<span class="agent-label">${esc(r.name)}</span>${state.unread["room:" + r.id] ? '<span class="nav-dot"></span>' : ""}</button>`,
      )
      .join("") || '<p class="nav-empty">暂无协作空间</p>';
  $("show-hidden").textContent = showHidden
    ? "收起隐藏伙伴"
    : "显示已隐藏的伙伴";
}
function renderHeader() {
  const b = currentBot(),
    r = currentRoom(),
    c = state.conversation,
    meta = currentMeta();
  const title = r?.name || b?.name || "你的 AI 工作空间";
  $("conversation-header").hidden = !c;
  $("breadcrumb").textContent = r
    ? "协作空间"
    : meta && meta.id !== meta.bot_id
      ? niceTitle(meta)
      : title;
  if (!c) return;
  const engine = state.engines?.find((e) => e.name === b?.engine);
  const missingCLI = !r && engine?.available === false && hasTools(engine.name);
  const source = r ? "群聊 · 自主回复" : agentName(b?.engine) || "";
  const status = c.closed ? "只读会话" : waitingForUser(c) || (c.busy ? (r ? "讨论中" : "正在回复") :
    missingCLI ? "未检测到 CLI" : "");
  $("conversation-header").innerHTML =
    `${r ? `<span class="avatar">${icon("hash")}</span>` : avatar(b || { name: "B" })}<div><h1>${esc(title)}</h1><p><span class="status-dot"></span>${esc([source, status].filter(Boolean).join(" · "))}</p></div><div class="header-actions">${r ? `<button class="room-people" type="button" data-room-members aria-controls="inspector" aria-label="查看 ${r.members.length} 位群成员">${icon("users")}<span>${r.members.length} 位成员</span></button>` : ""}${missingCLI ? '<button class="secondary" data-repair-agent>配置 CLI</button>' : !r && b?.engine === "bqbot" ? '<button class="secondary" data-repair-agent>模型服务</button>' : ""}${client && !r && b ? `<button type="button" class="icon-button" data-partner-config aria-label="伙伴配置" title="伙伴配置">${icon("settings")}</button>` : ""}<button class="icon-button" data-menu aria-label="更多操作">${icon("dots")}</button></div>`;
}
function renderWelcome() {
  const c = state.conversation,
    b = currentBot(),
    r = currentRoom();
  const empty = !(c?.messages?.length || c?.pending?.length || c?.busy);
  $("welcome").hidden = !empty;
  if (!empty) return;
  if (!c && client) {
    $("welcome").innerHTML = '<h2>已连接</h2><p>从列表选择对话，或在设置中管理已授权的模型连接。</p>';
    return;
  }
  if (!c) {
    if (!$("welcome").querySelector("[data-agent-directory]"))
      $("welcome").innerHTML = `<div class="welcome-emblem">${icon("chat")}</div><h2>选择 Agent</h2><p>选择伙伴使用的引擎，也可以用 Echo 离线试聊。</p><div data-agent-directory></div>`;
    return;
  }
  $("welcome").innerHTML =
    `<div class="welcome-emblem" aria-hidden="true">${r ? icon("users") : "bq"}</div>
      <h2>${r ? esc(r.name) : "与 " + esc(b?.name || "伙伴") + " 对话"}</h2>
      <p>${r ? "输入 @ 指定伙伴，或发给整个群聊。" : "发送消息，或选择一个任务开始。"}</p>
      <div class="suggestions">
        <button class="suggestion" data-prompt="帮我梳理一个想法。请先问我几个问题，了解我的目标和目前的思路。">${icon("spark")}<strong>梳理想法</strong><small>明确目标与下一步</small></button>
        <button class="suggestion" data-prompt="帮我写一份清晰、自然的内容。请先了解我的主题、读者和希望表达的观点。">${icon("pen")}<strong>起草内容</strong><small>从提纲开始写作</small></button>
        <button class="suggestion" data-prompt="帮我分析一个代码问题。请先询问技术栈、预期行为和我遇到的问题。">${icon("code")}<strong>分析代码</strong><small>定位问题与原因</small></button>
      </div>`;
}
function toolLinesHTML(message) {
  if (!message.tools?.length) return "";
  const statuses = { running: "进行中", completed: "已完成", failed: "失败", unconfirmed: "未收到最终结果" };
  const rows = message.tools.map((label, i) => {
    const result = message.tool_results?.[i];
    const status = statuses[result?.status];
    return `<li><div class="tool-heading"><span>${esc(label)}</span>${status ? `<small class="tool-status" data-status="${esc(result.status)}">${status}</small>` : ""}</div>${result?.output ? `<pre class="tool-output" tabindex="0" aria-label="工具输出"><code>${esc(result.output)}</code></pre>` : ""}</li>`;
  });
  return `<details class="tool-lines"><summary>工具与协作 · ${rows.length} 项活动</summary><ul>${rows.join("")}</ul></details>`;
}
function messageAuthor(m) {
  if (m.from) return m.from;
  if (m.role === "user") return "你";
  return botByID(m.bot_id)?.name || (!currentRoom() && currentBot()?.name) || "伙伴";
}
function messageExcerpt(m) {
  const text = m.text?.trim() || (m.attachments?.length ? (m.attachments[0].mime === "application/octet-stream" ? "[文件] " : "[图片] ") + (m.attachments[0].name || "") : m.tools?.[0] || "");
  return Array.from(text.replace(/\s+/gu, " ")).slice(0, 160).join("");
}
function messageHTML(m) {
  const author = messageAuthor(m);
  const human = m.role === "user" && !m.from;
  const b = botByID(m.bot_id) || { name: author };
  const destination = m.to_bot_id ? `<small class="handoff-to">转给 ${esc(botByID(m.to_bot_id)?.name || m.to_bot_id)}</small>` : "";
  const ref = m.reply_to;
  const quote = ref ? `<button class="message-quote" data-jump-message="${esc(ref.id)}" title="查看原消息"><strong>${esc(ref.author || "你")}</strong><span>${esc(ref.text)}</span></button>` : "";
  const reply = !state.conversation?.closed && (m.text || m.attachments?.length || m.tools?.length)
    ? `<button class="icon-button" data-reply-message="${esc(m.id)}" aria-label="回复这条消息" title="回复这条消息">${icon("reply")}</button>` : "";
  const speak = m.role === "assistant" ? `<button class="icon-button" data-speak-message="${esc(m.id)}" aria-label="朗读回复" title="朗读回复">${icon("sound")}</button>` : "";
  const inlineImages = new Set();
  const content = markdown(m.text, {attachments: m.attachments, loadedImages: chatMedia.loadedImages, inlineImages});
  return `${human ? `<span class="avatar">${icon("user")}</span>` : avatar(b)}<div class="message-content">
    <div class="message-heading"><strong>${esc(author)}</strong>${destination}<time>${time(m.at)}</time>
    <div class="message-actions">${reply}<button class="icon-button" data-copy-message="${esc(m.id)}" aria-label="复制消息" title="复制消息">${icon("copy")}</button>${speak}</div></div>
    ${quote}<div class="markdown">${content}</div>${attachmentsHTML(m.attachments, {inlineImages})}${toolLinesHTML(m)}</div>`;
}
function renderMessages(changed) {
  const c = state.conversation,
    stick = changed || nearBottom();
  const messages = c?.messages || [],
    sig = JSON.stringify([messages, c?.pending, c?.busy, c?.closed]);
  if (sig !== messageSignature) {
    messageSignature = sig;
    const existing = new Map(
      [...$("messages").children].map((el) => [el.dataset.id, el]),
    );
    for (const [index, m] of messages.entries()) {
      let el = existing.get(m.id);
      if (!el) {
        el = document.createElement("article");
        el.dataset.id = m.id;
      }
      existing.delete(m.id);
      const signature = JSON.stringify([{...m, attachments: undefined}, messageAuthor(m), !!c.closed]);
      const previous = el._attachments || [], current = m.attachments || [];
      if (el._signature !== signature || previous.length !== current.length ||
          current.some((a, i) => a.name !== previous[i].name || a.mime !== previous[i].mime || a.data !== previous[i].data)) {
        const disclosure = [...el.querySelectorAll(".html-source, .chat-document")].map(d => d.open);
        const offsets = [...el.querySelectorAll(".table-wrap, .math-display")].map(d => d.scrollLeft);
        const toolsOpen = el.querySelector(".tool-lines")?.open;
        const screenshotsOpen = el.querySelector(".computer-screenshots")?.open;
        el.className =
          "message " +
          (m.role === "user" && !m.from
            ? "user"
            : m.role === "error"
              ? "error"
              : "assistant");
        el.innerHTML = messageHTML(m);
        el._signature = signature;
        el._attachments = current;
        el.querySelectorAll(".html-source, .chat-document").forEach((d, i) => { if (disclosure[i]) d.open = true; });
        el.querySelectorAll(".table-wrap, .math-display").forEach((d, i) => { if (offsets[i]) d.scrollLeft = offsets[i]; });
        if (toolsOpen) el.querySelector(".tool-lines")?.setAttribute("open", "");
        if (screenshotsOpen) el.querySelector(".computer-screenshots")?.setAttribute("open", "");
      }
      const atIndex = $("messages").children[index];
      if (atIndex !== el) $("messages").insertBefore(el, atIndex || null);
    }
    for (const el of existing.values()) el.remove();
    $("pending").innerHTML = (c?.pending || [])
      .filter((p) => !messages.some((m) => m.id === p.id))
      .map(
        (p) =>
          `<div class="pending-message"><small>已排队</small>${esc(p.text)}${attachmentsHTML(p.attachments, {pending: true})}</div>`,
      )
      .join("");
    if (stick) requestAnimationFrame(bottom);
  }
  $("typing").hidden = !c?.busy;
  if (c?.busy) {
    const names = (c.active_members || []).map(id => botByID(id)?.name).filter(Boolean);
    const text = waitingForUser(c) || (names.length ? names.join("、") + " 正在处理…" : c.answering
      ? `正在回答 ${c.answering}…` : currentRoom() ? "伙伴们正在阅读群聊…" : `${currentBot()?.name || "Agent"} 正在回复…`);
    if ($("turn-status").textContent !== text) $("turn-status").textContent = text;
  }
}
function waitingForUser(c) {
  if (c.waiting_approval) return "等待桌面确认";
  if (!c.approvals?.length) return "";
  return c.approvals.some((a) => a.request.kind === "question") ? "等待你回答" : "等待工具审批";
}
function currentTurnAcceptsSteering() {
  const c = state.conversation;
  const engine = state.engines?.find((e) => e.name === currentBot()?.engine);
  return canSteer(c, engine, imageDrafts.get(c?.id));
}
function renderComposer() {
  const c = state.conversation,
    b = currentBot(),
    disabled = !c || c.closed;
  const steerable = currentTurnAcceptsSteering();
  $("composer-area").hidden = !c;
  $("draft").disabled = disabled;
  const reply = replyDrafts.get(conversationKey);
  $("reply-draft").hidden = disabled || !reply;
  if (!disabled && reply) {
    $("reply-author").textContent = "回复 " + reply.author;
    $("reply-excerpt").textContent = reply.text;
  }
  $("draft").placeholder = !c
    ? "添加 AI 伙伴，开始第一段对话。"
    : c.closed
      ? "这段会话为只读，可新建对话继续。"
      : c.busy
        ? (steerable ? "加入队列，或向当前轮次追加指令…" : "继续输入，消息会加入队列…")
        : `发消息给 ${currentRoom()?.name || b?.name || "伙伴"}…`;
  $("attach").disabled = disabled;
  modelPicker.render(b, !disabled && !!b && !c.room_id, !!c?.room_id);
  $("send-mode").hidden = !steerable;
  if ($("send-mode").hidden) $("send-mode").value = "queue";
  $("steer-hint").hidden = $("send-mode").hidden;
  $("steer-hint").textContent = /Mac/i.test(navigator.platform) ? "⌘ Enter 追加指令" : "Ctrl Enter 追加指令";
  const hasDraft =
    !!$("draft").value.trim() || !!imageDrafts.get(conversationKey)?.length;
  $("send").disabled = disabled || !hasDraft || sending.has(conversationKey);
  $("send").hidden = !!c?.busy && !hasDraft;
  $("stop").hidden = !c?.busy;
  $("attachments").innerHTML = (imageDrafts.get(conversationKey) || [])
    .map(
      (a, i) =>
        `<div class="attachment">${a.mime === "application/octet-stream" ? `<span class="draft-file">${esc(a.name)}</span>` : `<img src="data:${esc(a.mime)};base64,${esc(a.data)}" alt="${esc(a.name)}">`}<button type="button" class="close-button" data-remove-image="${i}" aria-label="移除 ${esc(a.name)}">${icon("close")}</button></div>`,
    )
    .join("");
}
function renderApprovals() {
  const approvals = state.conversation?.approvals || [],
    sig = JSON.stringify(approvals);
  computerUI.syncTakeover(approvals);
  if (sig === approvalSignature) return;
  approvalSignature = sig;
  // Providers can reuse a question ID in different bots.
  const key = (bot, id) => JSON.stringify([bot, id]);
  const answers = new Map([...$("approvals").querySelectorAll("[data-answer]")].map((input) =>
    [key(input.closest("[data-bot]").dataset.bot, input.dataset.answer), input.value]));
  $("approvals").innerHTML = approvals.map(({ bot_id, request: r }) => {
    if (r.kind === "takeover") return `<section class="approval" data-approval="${esc(r.id)}" data-bot="${esc(bot_id)}">
      <h4>${esc(botByID(bot_id)?.name || "伙伴")} · 等待你接管浏览器</h4><p>${esc(r.question)}</p>
      <p class="form-help">在工作区内完成操作。密码和验证码请直接输入网页。</p>
      <div class="approval-actions"><button class="secondary" data-decision="deny">拒绝</button>
      <button class="primary" data-open-takeover>打开并接管指定标签页</button></div></section>`;
    const question = r.kind === "question";
    const answer = answers.get(key(bot_id, r.id)) || "";
    const options = (r.options || []).map((option) =>
      `<button type="button" data-answer-choice="${esc(option)}" aria-pressed="${answer === option}">${esc(option)}</button>`).join("");
    return `<section class="approval" data-approval="${esc(r.id)}" data-bot="${esc(bot_id)}">
      <h4>${esc(botByID(bot_id)?.name || "伙伴")} · ${question ? "需要你的回答" : "请求使用 " + esc(r.tool || "工具")}</h4>
      ${r.question ? `<p>${esc(r.question)}</p>` : ""}${!question && r.input ? `<pre>${esc(JSON.stringify(r.input, null, 2))}</pre>` : ""}
      ${question ? `${options ? `<div class="answer-choices" role="group" aria-label="建议回答">${options}</div>` : ""}<input aria-label="你的回答" data-answer="${esc(r.id)}" placeholder="输入回答" value="${esc(answer)}">` : ""}
      <div class="approval-actions"><button class="secondary" data-decision="deny">拒绝</button><button class="primary" data-decision="${question ? "answer" : "allow"}">${question ? "提交回答" : "允许本次"}</button></div></section>`;
  }).join("");
}
function roomMembersHTML(room, conversation) {
  const members = room.members.map(botByID).filter(Boolean);
  return `<div class="section-label">群成员</div><ul class="room-roster">${members.map((b) => {
    const status = conversation.active_members?.includes(b.id) ? "处理中" : "";
    const description = [b.id === room.lead_id ? "负责人" : agentName(b.engine), status].filter(Boolean).join(" · ");
    return `<li><button type="button" data-address-member="${esc(b.id)}" aria-label="在输入框提及 ${esc(b.name)}" ${conversation.closed ? "disabled" : ""}>
      ${avatar(b)}<span><strong>${esc(b.name)}</strong><small>${esc(description)}</small></span><span class="mention-action" aria-hidden="true">@</span>
    </button></li>`;
  }).join("")}</ul>`;
}

function renderInspector() {
  const b = currentBot(),
    r = currentRoom(),
    c = state.conversation;
  const panel = $("inspector"), button = $("details");
  const label = r ? "群聊详情" : "伙伴详情";
  button.disabled = !c;
  button.title = label;
  button.setAttribute("aria-label", label);
  panel.hidden = !detailsOpen || !c;
  button.setAttribute("aria-expanded", String(!panel.hidden));
  if (panel.hidden) return;
  if (!client && !r && b && !workDirs.has(b.id)) {
    workDirs.set(b.id, "");
    bridge("WorkDir", b.id)
      .then((dir) => {
        workDirs.set(b.id, dir);
        if (currentBot()?.id === b.id) renderInspector();
      })
      .catch(() => workDirs.delete(b.id));
  }

  const row = (name, value) => `<div class="detail-row"><span>${name}</span><strong>${esc(value)}</strong></div>`;
  const profile = r ? r.instructions : b?.persona;
  const config = r ? roomMembersHTML(r, c) : `<div class="section-label">运行配置</div>
    ${row("引擎", agentName(b?.engine))}${row("模型", b?.model || "默认模型")}`;
  const approvalModes = { ask: "逐次询问", "auto-edit": "自动编辑", "full-auto": "完全自动" };
  const actions = [];
  if (client && !r && b) actions.push(`<button class="detail-action" data-partner-config>${icon("settings")}伙伴配置</button>`);
  if (!client) {
    actions.push(`<button class="detail-action" data-edit>${icon("settings")}编辑${r ? "空间" : "伙伴"}</button>`,
      `<button class="detail-action" data-memories>${icon("memory")}对话记忆</button>`);
    if (!r) actions.push(`<button class="detail-action" data-folder>${icon("folder")}打开工作目录</button>`);
  }
  if (!r && b && (!client || state.can_create)) {
    actions.push(`<button class="detail-action" data-new-thread>${icon("compose")}新建对话</button>`);
  }
  const html = `<div class="section-label"><span>${r ? "空间详情" : "关于这位伙伴"}</span><button class="close-button" data-hide-details aria-label="关闭详情" title="关闭详情">${icon("close")}</button></div>
    ${r ? `<span class="avatar large">${icon("hash")}</span>` : avatar(b, true)}
    <h3>${esc(r?.name || b?.name)}</h3>${profile ? `<p>${esc(profile)}</p>` : ""}
    ${config}${row(client ? "已载入消息" : "消息", (c.messages?.length || 0) + " 条")}
    ${!r && hasTools(b?.engine) && (!client || b?.approval_mode) ? row("工具权限", approvalModes[b?.approval_mode] || "逐次询问") : ""}
    ${!r && workDirs.get(b?.id) ? row("工作目录", workDirs.get(b.id)) : ""}
    ${actions.length ? "<hr>" + actions.join("") : ""}`;
  // Keep focus on the open panel when the paired client polls the same conversation.
  if (html !== inspectorMarkup) {
    panel.innerHTML = html;
    inspectorMarkup = html;
  }
}

function field(label, name, value = "", options = {}) {
  const control = options.textarea
    ? `<textarea name="${name}" ${options.required ? "required" : ""}>${esc(value)}</textarea>`
    : options.select
      ? `<select name="${name}">${options.select
          .map((item) => {
            const [v, label] = Array.isArray(item) ? item : [item, item];
            return `<option value="${esc(v)}" ${v === value ? "selected" : ""}>${esc(label)}</option>`;
          })
          .join("")}</select>`
      : `<input name="${name}" value="${esc(value)}" ${options.required ? "required" : ""} ${options.max ? `maxlength="${options.max}"` : ""} placeholder="${esc(options.placeholder || "")}">`;
  return `<label class="form-field"><span>${esc(label)}</span>${control}</label>`;
}
function openDialog(title, body, onSubmit) {
  modelPicker.close();
  const generation = ++dialogGeneration;
  syncAgentFields = null;
  $("dialog-body").onclick = null;
  $("dialog-title").textContent = title;
  $("dialog-error").hidden = true;
  $("dialog-body").innerHTML = body;
  $("dialog-body").parentElement.scrollTop = 0;
  if (!$("dialog").open) $("dialog").showModal();
  const form = $("dialog-body").querySelector("form");
  if (form && onSubmit)
    form.onsubmit = async (e) => {
      e.preventDefault();
      const submit = form.querySelector("[type=submit]");
      if (submit.disabled) return;
      submit.disabled = true;
      $("dialog-error").hidden = true;
      try {
        await onSubmit(new FormData(form), form);
        if (dialogGeneration === generation) $("dialog").close();
      } catch (err) {
        if (dialogGeneration === generation) {
          $("dialog-error").textContent = err.message;
          $("dialog-error").hidden = false;
        }
      } finally {
        submit.disabled = false;
      }
    };
  requestAnimationFrame(() =>
    form?.isConnected && !form.hasAttribute("data-type-form") && form.querySelector("input,textarea,select")?.focus(),
  );
}
const dialogActions = (label) =>
  `<div class="dialog-actions"><button type="button" class="secondary" data-cancel>取消</button><button type="submit" class="primary">${label}</button></div>`;
function openAgentPicker() {
  openDialog("选择 Agent", '<div data-agent-directory></div>');
  renderAgentDirectory($("dialog-body").firstElementChild, state, icon);
}

async function openPartnerConfig(b) {
  if (!b) return;
  openDialog("伙伴配置", '<p class="form-help" role="status">正在读取伙伴配置…</p>');
  const generation = dialogGeneration;
  let config;
  try {
    config = await bridge("PartnerConfig", b.id);
  } catch (error) {
    if ($("dialog").open && dialogGeneration === generation) {
      $("dialog-body").textContent = error.status === 404 ? "请更新并重启电脑上的 bqbot，再打开伙伴配置。" : error.message;
    }
    return;
  }
  if (!$("dialog").open || dialogGeneration !== generation) return;
  if (currentRoom() || currentBot()?.id !== b.id) return $("dialog").close();
  openBot({ ...config.profile, id: b.id }, { config });
}

function openBot(b, { engine, config } = {}) {
  if (!b && !engine) return openAgentPicker();
  const original = b || { engine, name: agentName(engine), approval_mode: "ask" };
  const profile = field("伙伴名称", "name", original.name, { required: true, max: 120 });
  const details = `<details class="agent-profile-details"${b ? " open" : ""}><summary>伙伴资料</summary>
    ${field("头像文字 / Emoji", "avatar", original.avatar, { max: 8, placeholder: "留空使用名字首字" })}
    ${field("角色与工作方式", "persona", original.persona, { textarea: true })}</details>`;
  const computer = b && !client ? `<section class="menu-group settings-links"><h3>电脑</h3><div class="menu-items"><button type="button" data-bot-computer>${icon("monitor")}<span><strong>伙伴的电脑</strong><small data-computer-status>正在读取…</small></span>${icon("next")}</button></div></section><p class="form-help">配置电脑会离开此页面，未保存的伙伴修改不会保留。</p>` : "";
  openDialog(
    b ? "编辑 AI 伙伴" : "添加 AI 伙伴",
    `<form>${profile}${chatFields(field, original)}
      ${b ? '<p class="form-help">此设置适用于这位伙伴的所有会话，从下一轮起生效。更换 Agent 或模型后会保留聊天记录，重新建立引擎会话。</p>' : ""}
      ${details}${computer}${dialogActions(b ? "保存更改" : "创建并开始对话")}</form>`,
    async (data) => {
      const latest = b && botByID(b.id);
      if (b && !latest) throw new Error("这位伙伴已删除，请重新选择。");
      const profile = Object.fromEntries(data);
      profile.name = profile.name.trim();
      profile.model = profile.model.trim();
      if (config) {
        await mutate({ kind: "save-partner-config", id: b.id, revision: config.revision, profile });
      } else {
        await mutate({ kind: "save-bot", bot: { ...(latest || original), ...profile } });
      }
    },
  );
  const form = $("dialog-body").querySelector("form");
  syncAgentFields = config
    ? bindChatFields(form, original, () => config.engines)
    : bindChatFields(form, original, () => modelPicker.entries(), (engine) => modelPicker.load(engine));
  if (!computer) return;
  const status = form.querySelector("[data-computer-status]");
  computerUI
    .summary(b.id)
    .then((text) => (status.textContent = text))
    .catch(() => (status.textContent = "无法读取电脑配置"));
  form.querySelector("[data-bot-computer]").onclick = run(() =>
    computerUI.configure(b.id),
  );
}
function openThread() {
  const b = currentBot();
  if (!b) return;
  openDialog(
    "新建对话",
    `<form><p class="form-help">与 ${esc(b.name)} 开始独立的上下文，原有对话会保留。</p>${field("对话名称", "title", "", { required: true, max: 120, placeholder: "这次想聊些什么？" })}${dialogActions("新建对话")}</form>`,
    (data) =>
      mutate({ kind: "create-thread", bot_id: b.id, text: data.get("title") }),
  );
}
function openRoom(r) {
  if (!state.bots?.length) {
    notify("先添加一位 AI 伙伴，再创建协作空间。");
    return;
  }
  const original = r ? structuredClone(r) : { members: [], reply_mode: "lead" };
  openDialog(
    r ? "编辑协作空间" : "创建群聊",
    `<form><fieldset class="member-picker"><legend>参与伙伴</legend><div class="member-options">${state.bots.map((b) => `<label class="check-label"><input type="checkbox" name="members" value="${esc(b.id)}" ${original.members.includes(b.id) ? "checked" : ""}>${avatar(b)}<span>${esc(b.name)}<br><small>${esc(agentName(b.engine))}</small></span></label>`).join("")}</div></fieldset>${field("空间名称", "name", original.name, { max: 120, placeholder: "留空时使用成员名称" })}<div class="form-row">${field("负责人", "lead_id", "", { select: [] })}${field(
      "优先发言",
      "reply_mode",
      original.reply_mode,
      {
        select: [
          ["lead", "负责人优先"],
          ["auto", "由决策模型选择"],
        ],
      },
    )}</div><p class="form-help">@ 一位或多位伙伴时，仅被点名的伙伴参与回复。未点名时，全体伙伴自行决定是否发言。</p>${field("共享指令", "instructions", original.instructions, { textarea: true })}${client ? "" : field("工作目录", "work_dir", original.work_dir, { placeholder: "可选，使用本机绝对路径" })}${dialogActions(r ? "保存更改" : "创建空间")}</form>`,
    (data) => {
      if (!data.has("members")) throw new Error("请至少选择一位伙伴");
      return mutate({
        kind: "save-room",
        room: {
          ...original,
          ...Object.fromEntries(data),
          members: data.getAll("members"),
        },
      });
    },
  );
  const form = $("dialog-body").querySelector("form");
  const updateLead = (preferred) => {
    const ids = new FormData(form).getAll("members");
    const select = form.elements.lead_id;
    select.replaceChildren(new Option("按成员顺序", ""), ...ids.map((id) => new Option(botByID(id)?.name || id, id)));
    select.value = ids.includes(preferred) ? preferred : "";
  };
  updateLead(original.lead_id);
  form.onchange = (event) => {
    if (event.target.name === "members") updateLead(form.elements.lead_id.value);
  };
}
async function openSettings(preferred, fromPicker = false) {
  if (client) {
    const providers = await action({kind:"providers"});
    openDialog("模型提供商", '<form><div id="paired-providers"></div></form>');
    const root = $("paired-providers");
    bindProviderSettings(root,root.closest("form"),providers,{icon,update: provider => mutate({kind:"update-provider",provider})});
    return;
  }
  const generation = dialogGeneration;
  const settings = await action({ kind: "settings" });
  if (generation !== dialogGeneration) return;
  const engines = (state.engines?.length ? state.engines.map(e => e.name) : ["bqbot", "claude", "codex", "pi", "grok", "openai"]).filter(name => name !== "echo");
  let selected = preferred || (engines.includes("bqbot") ? "bqbot" : engines[0]);
  const select = !preferred && engines.length ? field("选择 Agent", "engine", selected, {
    select: engines.map((id) => [id, agentName(id)]),
  }) : "";
  openDialog(
    preferred === "bqbot" ? "bqbot 模型提供商" : preferred ? `配置 ${agentName(preferred)}` : "引擎设置",
    `<form>${select}<div id="engine-settings"></div>
      <div data-engine-actions>${fromPicker ? '<div class="dialog-actions"><button type="button" class="secondary" data-back-agents>返回列表</button><button type="submit" class="primary">保存并重新检测</button></div>' : selected ? dialogActions(preferred ? "保存并重新检测" : "保存设置") : ""}</div></form>`,
    async () => {
      keep();
      await mutate({ kind: "save-settings", settings });
      modelPicker.clear(); renderComposer();
      if (fromPicker && form.isConnected && $("dialog").open) openAgentPicker();
      notify("引擎设置已保存");
    },
  );
  $("settings-nav").hidden = !!preferred;
  for (const button of $("settings-nav").children) {
    button.setAttribute("aria-current", button.hasAttribute("data-engine-home") ? "page" : "false");
  }
  const form = $("dialog-body").querySelector("form");
  const saveLegacy = form.onsubmit;
  const keep = () => {
    if (!selected || selected === "bqbot") return;
    const cfg = { ...settings[selected] };
    for (const key of ["path", "base_url", "api_key_env"]) {
      if (form.elements[key]) cfg[key] = form.elements[key].value.trim();
    }
    cfg.models = form.elements.models.value.split(/[,\n]/).map((s) => s.trim()).filter(Boolean);
    settings[selected] = cfg;
  };
  const load = () => {
    if (!selected) return;
    form.querySelector("[data-engine-actions]").hidden = selected === "bqbot";
    form.onsubmit = saveLegacy;
    if (selected === "bqbot") {
      form.onsubmit = e => e.preventDefault();
      const root = document.createElement("div");
      root.className = "provider-editor";
      root.setAttribute("role", "group");
      root.textContent = "正在读取模型连接…";
      $("engine-settings").replaceChildren(root);
      action({kind: "providers"}).then(providerState => {
        if (!root.isConnected || !$("dialog").open) return;
        bindProviderSettings(root, form, providerState, {
          legacy: settings.bqbot, fromPicker, icon,
          update: async provider => {
            const result = await mutate({kind: "update-provider", provider});
            modelPicker.clear(); renderComposer();
            notify(provider.action === "remove" ? "模型连接已移除" : provider.action === "save" ? "已保存并使用模型连接" : "模型连接已切换");
            return result;
          },
        });
      }).catch(e => { if (root.isConnected) root.textContent = e.message; });
      return;
    }
    const s = settings[selected] || {};
    const connection = selected === "openai"
      ? `${field("API 地址", "base_url", s.base_url, { placeholder: "https://api.openai.com/v1" })}${field("密钥环境变量名称", "api_key_env", s.api_key_env, { placeholder: "OPENAI_API_KEY" })}<p class="form-help">密钥由本地服务从环境变量读取，只需在此填写变量名。</p>`
      : `${field("CLI 路径", "path", s.path, { placeholder: `默认使用 PATH 中的 ${selected}` })}<p class="form-help">先在终端完成 CLI 安装和登录。如果已安装但未被检测到，可填写可执行文件的完整路径。</p>`;
    $("engine-settings").innerHTML = connection +
      field("模型列表（逗号或换行分隔）", "models", (s.models || []).join("\n"), { textarea: true });
  };
  if (form.elements.engine) form.elements.engine.onchange = () => {
    keep();
    selected = form.elements.engine.value;
    load();
  };
  load();
}
async function openRouting() {
  const r = await action({ kind: "routing" });
  openDialog(
    "群聊决策模型",
    `<form><p class="form-help">群聊启用自动选择时，此模型决定哪位伙伴先阅读消息。</p>${field("API 地址", "base_url", r.base_url, { required: true })}${field("密钥环境变量", "api_key_env", r.api_key_env)}${field("模型 ID", "model", r.model)}${dialogActions("保存配置")}</form>`,
    (data) =>
      mutate({ kind: "save-routing", routing: Object.fromEntries(data) }),
  );
}
async function openMemories(
  scopeID = state.conversation?.room_id || state.conversation?.id,
) {
  if (!scopeID) return;
  const botWide = scopeID.startsWith("bot:");
  const notes = (await action({ kind: "memories", scope: scopeID })) || [];
  openDialog(
    botWide ? "伙伴长期记忆" : "对话记忆",
    `<p class="form-help">${botWide ? "这位伙伴在私聊和群聊时都能使用这里的笔记。" : "这些笔记只在当前对话中使用。"}</p><div id="memory-list">${notes.map((n) => `<div class="memory-item"><p>${esc(n.text)}</p><div class="memory-actions"><button data-edit-memory="${esc(n.id)}">编辑</button><button data-delete-memory="${esc(n.id)}" class="danger">删除</button></div></div>`).join("") || '<p class="form-help">还没有记忆。</p>'}</div><form>${field("添加一条记忆", "text", "", { textarea: true, required: true })}${dialogActions("保存记忆")}</form>`,
    async (data) => {
      await mutate({
        kind: "save-memory",
        scope: scopeID,
        memory: { text: data.get("text") },
      });
      await openMemories(scopeID);
    },
  );
  $("memory-list").onclick = run(async (e) => {
    const del = e.target.closest("[data-delete-memory]"),
      edit = e.target.closest("[data-edit-memory]");
    if (del) {
      const id = del.dataset.deleteMemory;
      confirmAction(
        "删除这条记忆？",
        "删除后，这条笔记将不再进入后续对话上下文。",
        async () => {
          await mutate({ kind: "delete-memory", scope: scopeID, id });
          await openMemories(scopeID);
        },
      );
    }
    if (edit) {
      const note = notes.find((n) => n.id === edit.dataset.editMemory);
      openDialog(
        "编辑记忆",
        `<form>${field("记忆内容", "text", note.text, { textarea: true, required: true })}${dialogActions("保存更改")}</form>`,
        async (data) => {
          await mutate({
            kind: "save-memory",
            scope: scopeID,
            memory: { ...note, text: data.get("text") },
          });
          await openMemories(scopeID);
        },
      );
    }
  });
}
function confirmAction(title, description, fn) {
  openDialog(
    title,
    `<form><p class="form-help">${esc(description)}</p>${dialogActions("确认")}</form>`,
    fn,
  );
}
function openMenu() {
  const b = currentBot(),
    r = currentRoom(),
    c = state.conversation;
  if (!c) return;
  const groups = r
    ? [
        ["空间", [["edit", "编辑协作空间", "settings"], ["memory", "对话记忆", "memory"]]],
        ["", [["delete", "删除协作空间", "trash"]]],
      ]
    : [
        [
          "对话",
          [
            ["new", "新建对话", "compose"],
            ["memory", "对话记忆", "memory"],
            ...(c.closed
              ? []
              : [
                  ["compact", "压缩当前上下文", "archive"],
                  ["close", "关闭当前对话", "close"],
                ]),
            ["closed", showClosed ? "收起已关闭对话" : "显示已关闭对话", "chevron"],
          ],
        ],
        [
          "伙伴",
          [
            ["edit", "伙伴配置", "settings"],
            ["bot-memory", "伙伴长期记忆", "memory"],
            ...(!b?.primary ? [["primary", "设为主 Bot", "users"]] : []),
            ["pin", b?.pinned ? "取消置顶" : "置顶伙伴", "pin"],
            ["unread", "标记为未读", "chat"],
            ["clone", "复制伙伴", "copy"],
            ["hidden", b?.hidden ? "显示伙伴" : "隐藏伙伴", "user"],
          ],
        ],
        [
          "本机",
          [
            ["folder", "打开工作目录", "folder"],
            ["cursor", "复制会话 ID", "hash"],
          ],
        ],
        ["", [["delete", "删除伙伴", "trash"]]],
      ];
  openDialog(
    "对话与伙伴",
    `<div class="menu-list">${groups
      .map(
        ([title, items]) =>
          `<section class="menu-group">${title ? `<h3>${title}</h3>` : ""}<div class="menu-items">${items
            .map(
              ([key, label, name]) =>
                `<button data-menu-action="${key}" class="${key === "delete" ? "danger" : ""}">${icon(name)}<span>${label}</span></button>`,
            )
            .join("")}</div></section>`,
      )
      .join("")}</div>`,
  );
  $("dialog-body").onclick = run(async (e) => {
    const key = e.target.closest("[data-menu-action]")?.dataset.menuAction;
    if (!key) return;
    $("dialog-body").onclick = null;
    $("dialog").close();
    if (key === "edit") {
      r ? openRoom(r) : openBot(b);
      return;
    }
    if (key === "new") {
      openThread();
      return;
    }
    if (key === "primary") {
      await mutate({ kind: "set-primary", id: b.id });
      notify(`${b.name} 已设为主 Bot`);
      return;
    }
    if (key === "memory") {
      await openMemories();
      return;
    }
    if (key === "bot-memory") {
      await openMemories("bot:" + b.id);
      return;
    }
    if (key === "folder") {
      await bridge("OpenWorkDir", b.id);
      return;
    }
    if (key === "cursor") {
      await bridge("Copy", currentMeta()?.cursor || b.cursor || "");
      notify("会话 ID 已复制");
      return;
    }
    if (key === "clone") {
      await mutate({ kind: "clone-bot", id: b.id });
      return;
    }
    if (key === "closed") {
      showClosed = !showClosed;
      renderNavigation();
      return;
    }
    if (["pin", "hidden", "unread"].includes(key)) {
      const bot = { ...b };
      if (key === "pin") bot.pinned = !bot.pinned;
      if (key === "hidden") bot.hidden = !bot.hidden;
      if (key === "unread") bot.unread = true;
      await mutate({ kind: "save-bot", bot });
      return;
    }
    if (key === "compact") {
      confirmAction(
        "压缩当前上下文？",
        "会话将使用摘要和最近消息继续，完整记录仍保留。",
        () => mutate({ kind: "compact", id: c.id }),
      );
      return;
    }
    if (key === "close") {
      confirmAction(
        "关闭这段对话？",
        "保留消息记录，关闭后不能继续发送消息。",
        () => mutate({ kind: "close-thread", id: c.id }),
      );
      return;
    }
    if (key === "delete")
      confirmAction(
        `删除${r ? "空间" : "伙伴"}「${r?.name || b.name}」？`,
        "此操作会删除相关对话记录，无法撤销。",
        () =>
          mutate({ kind: r ? "delete-room" : "delete-bot", id: r?.id || b.id }),
      );
  });
}
function openSearch() {
  $("settings-nav").hidden = true;
  openDialog(
    "搜索对话",
    `<form><div class="form-row" style="grid-template-columns:1fr auto"><input name="query" aria-label="搜索关键词" placeholder="搜索想法、问题或关键词…" required maxlength="512"><button class="primary" type="submit">搜索</button></div></form><div id="search-results"><p class="form-help">在所有伙伴、协作空间和已关闭对话中查找。</p></div>`,
  );
  const form = $("dialog-body").querySelector("form");
  let version = 0;
  form.onsubmit = run(async (e) => {
    e.preventDefault();
    const request = ++version;
    const generation = dialogGeneration;
    $("search-results").innerHTML = '<p class="form-help">正在查找…</p>';
    let results;
    try {
      results =
        (await action({ kind: "search", text: form.elements.query.value })) ||
        [];
    } catch (err) {
      if (generation === dialogGeneration)
        $("search-results").innerHTML =
          `<p class="form-error">${esc(err.message)}</p>`;
      return;
    }
    if (request !== version || generation !== dialogGeneration) return;
    $("search-results").innerHTML =
      results
        .map(
          (r, i) =>
            `<button class="search-result" data-result="${i}"><small>${esc(r.room_id ? state.rooms.find((x) => x.id === r.room_id)?.name : botByID(r.bot_id)?.name)} · ${time(r.message.at)}</small><p>${esc(r.message.text.slice(0, 300))}</p></button>`,
        )
        .join("") ||
      '<p class="form-help">没有找到相关消息，试试其他关键词。</p>';
    $("search-results").onclick = run(async (e) => {
      const el = e.target.closest("[data-result]");
      if (!el) return;
      const r = results[Number(el.dataset.result)];
      await mutate({
        kind: "select",
        id: r.room_id || r.thread_id || r.bot_id,
        scope: r.room_id ? "room" : "thread",
      });
      $("dialog").close();
      requestAnimationFrame(() => {
        const el = [...$("messages").children].find(
          (el) => el.dataset.id === r.message.id,
        );
        el?.scrollIntoView({ block: "center" });
        el?.classList.add("highlight");
      });
    });
  });
  requestAnimationFrame(() => form.elements.query.focus());
}

const mentions = createMentionPicker($("draft"), $("mention-members"),
  () => (currentRoom()?.members || []).map(botByID).filter(Boolean), avatar);

$("draft").addEventListener("input", () => {
  drafts.set(conversationKey, $("draft").value);
  resizeDraft();
  renderComposer();
});
async function send(steer = false) {
  const c = state.conversation;
  if (!c || c.closed || sending.has(c.id)) return;
  const key = c.id,
    text = $("draft").value,
    reply = replyDrafts.get(key),
    attachments = imageDrafts.get(key) || [];
  if (!text.trim() && !attachments.length) return;
  mentions.close();
  sending.add(key);
  renderComposer();
  try {
    await action({
      kind: "send",
      ...scope(c),
      text,
      reply_to: reply?.id,
      attachments,
      mode: currentTurnAcceptsSteering() && (steer || $("send-mode").value === "steer") ? "steer" : "queue",
    });
    // Preserve edits made while the service admitted this message.
    if ((drafts.get(key) || "") === text) {
      drafts.delete(key);
      if (replyDrafts.get(key) === reply) replyDrafts.delete(key);
      if (conversationKey === key) {
        $("draft").value = "";
        resizeDraft();
      }
    }
    if (imageDrafts.get(key) === attachments) imageDrafts.delete(key);
    await refresh();
    if (conversationKey === key) {
      bottom();
      $("draft").focus();
    }
  } finally {
    sending.delete(key);
    renderComposer();
  }
}
$("draft").addEventListener("keydown", (e) => {
  if (mentions.handleKey(e)) return;
  if (e.key === "Enter" && !e.shiftKey) {
    e.preventDefault();
    send(e.metaKey || e.ctrlKey).catch(showError);
  }
});
$("send").onclick = run(() => send());
$("stop").onclick = run(async () => {
  const c = state.conversation;
  if (c) await mutate({ kind: "stop", ...scope(c) });
});
async function addAttachments(source) {
  const key = conversationKey;
  const images = await (source ? bridge("PickAttachments", source) : bridge("PickAttachments"));
  if (!images.length) return;
  const existing = imageDrafts.get(key) || [];
  if (existing.length + images.length > 4)
    throw new Error("每条消息最多添加 4 个附件");
  if ([...existing, ...images].reduce((n,a) => n + Math.floor(a.data.length * 3 / 4) - (a.data.endsWith("==") ? 2 : a.data.endsWith("=") ? 1 : 0), 0) > 12 * 1024 * 1024)
    throw new Error("每条消息的附件合计上限为 12 MiB");
  imageDrafts.set(key, [...existing, ...images]);
  if (key === conversationKey) renderComposer();
}
const closeAttachmentMenu = bindAttachmentMenu({
  button: $("attach"), menu: $("attachment-menu"), draft: $("draft"),
  enabled: window.Capacitor?.getPlatform?.() === "ios",
  pick: run(addAttachments),
});
$("attachments").onclick = (e) => {
  const el = e.target.closest("[data-remove-image]");
  if (!el) return;
  const images = [...(imageDrafts.get(conversationKey) || [])];
  images.splice(Number(el.dataset.removeImage), 1);
  imageDrafts.set(conversationKey, images);
  renderComposer();
};
$("bots").onclick = run(async (e) => {
  const el = e.target.closest("[data-select]");
  if (el) await mutate({ kind: "select", id: el.dataset.select });
});
$("rooms").onclick = run(async (e) => {
  const el = e.target.closest("[data-room]");
  if (el) await mutate({ kind: "select", id: el.dataset.room, scope: "room" });
});
$("new-bot").onclick = () => openBot();
const handleAgentChoice = run(async (event) => {
  const button = event.target.closest("button");
  if (!button) return;
  if (button.hasAttribute("data-probe-engines")) await mutate({ kind: "probe-engines" });
  else if (button.dataset.setupAgent) await openSettings(button.dataset.setupAgent, true);
  else if (button.dataset.launchAgent) openBot(null, { engine: button.dataset.launchAgent });
  else if (button.hasAttribute("data-back-agents")) openAgentPicker();
});
$("welcome").addEventListener("click", handleAgentChoice);
$("dialog").addEventListener("click", handleAgentChoice);
$("new-room").onclick = () => openRoom();
$("new-thread").onclick = openThread;
const modelPicker = createModelPicker({
  getBot: currentBot, getKey: () => conversationKey, getEngines: () => state.engines || [],
  read: (engine) => bridge("Models", engine),
  save: (id, bot) => mutate({ kind: "model-options", id, bot }),
  updated: () => { renderComposer(); if ($("dialog").open) syncAgentFields?.(); },
});
$("details").onclick = () => {
  detailsOpen = !detailsOpen;
  renderInspector();
  if (detailsOpen) $("inspector").querySelector("[data-hide-details]")?.focus({ preventScroll: true });
};
const toolsUI = createToolsUI({ bridge, openDialog, field, dialogActions, getBots: () => state.bots || [], notify, run });
const remoteUI = createRemoteUI({ bridge, openDialog, field, dialogActions, notify, run });
const teamUI = createTeamUI({ bridge, openDialog, field, dialogActions, notify, run, refresh, getRooms: () => state.rooms || [] });
const voiceUI = createVoiceUI({
  bridge, openDialog, field, dialogActions, notify, run,
  getConversation: () => state.conversation,
  sendText: async (text, captured) => {
    if (!captured || captured.closed) throw new Error("请选择可发送消息的对话");
    await mutate({ kind: "send", ...scope(captured), text, mode: "queue" });
  },
  setDraft: (text) => {
    if (!state.conversation || state.conversation.closed) return;
    $("draft").value = text;
    drafts.set(conversationKey, text);
    resizeDraft();
    renderComposer();
  },
});
const computerUI = createComputerUI({ bridge, openDialog, field, dialogActions, getBots: () => state.bots || [], getConversation: () => state.conversation, notify, run });
window.addEventListener("pagehide", () => { voiceUI.shutdown(); computerUI.shutdown(); });
$("computer-panel").onclick = run(() => computerUI.openFor(currentRoom() ? "" : currentBot()?.id));
$("dictate").onclick = run(() => voiceUI.dictate());
$("voice-call").onclick = run(() => voiceUI.toggleCall());
$("voice-stop").onclick = run(() => voiceUI.stop());
if (!(globalThis.SpeechRecognition || globalThis.webkitSpeechRecognition)) {
  for (const id of ["dictate", "voice-call"]) {
    $(id).disabled = true;
    $(id).title = "此 WebView 不支持语音识别，请使用系统键盘听写";
  }
}
$("settings").onclick = run(() => openSettings());
$("search").onclick = openSearch;
$("show-hidden").onclick = run(async () => {
  showHidden = !showHidden;
  await mutate({ kind: "visibility", show_hidden: showHidden });
});
$("close-dialog").onclick = () => $("dialog").close();
$("dialog").addEventListener("close", () => {
  if (!$("dialog").open) {
    const providerKey = $("dialog-body").querySelector('[name="provider_key"]');
    if (providerKey) providerKey.value = "";
    computerUI.shutdown();
    $("settings-nav").hidden = true;
    syncAgentFields = null;
    dialogGeneration++;
    $("dialog-body").onclick = null;
  }
});
$("dialog").addEventListener("click", (e) => {
  if (e.target.closest("[data-cancel]")) $("dialog").close();
});
$("settings-nav").onclick = run(async (e) => {
  const button = e.target.closest("button");
  if (!button) return;
  const nav = $("settings-nav");
  const pages = {
    engineHome: openSettings, routing: openRouting, toolsHome: toolsUI.home,
    computerHome: computerUI.home, voiceHome: voiceUI.home, teamHome: teamUI.home,
    remoteHome: remoteUI.home, update: () => bridge("CheckForUpdates"),
  };
  const key = Object.keys(button.dataset)[0];
  if (!pages[key]) return;
  nav.inert = true;
  try {
    computerUI.shutdown();
    await pages[key]();
    if (key !== "update") {
      for (const item of nav.children) item.setAttribute("aria-current", item === button ? "page" : "false");
    }
  } finally {
    nav.inert = false;
  }
});
$("welcome").onclick = (e) => {
  const el = e.target.closest("[data-prompt]");
  if (!el) return;
  if (!state.conversation) {
    openBot();
    return;
  }
  $("draft").value = el.dataset.prompt;
  drafts.set(conversationKey, el.dataset.prompt);
  resizeDraft();
  renderComposer();
  $("draft").focus();
};
$("conversation-header").onclick = run(async (e) => {
  if (e.target.closest("[data-partner-config]")) return openPartnerConfig(currentBot());
  if (e.target.closest("[data-menu]")) openMenu();
  if (e.target.closest("[data-room-members]")) {
    detailsOpen = true;
    renderInspector();
    $("inspector").querySelector("[data-address-member]")?.focus();
  }
  if (e.target.closest("[data-repair-agent]")) await openSettings(currentBot().engine);
});
$("status").onclick = run(async (e) => {
  if (e.target.closest("[data-dismiss]"))
    await mutate({ kind: "dismiss-status" });
});
$("inspector").onclick = run(async (e) => {
  if (e.target.closest("[data-partner-config]")) return openPartnerConfig(currentBot());
  const member = e.target.closest("[data-address-member]");
  if (member && currentRoom()) {
    if (matchMedia("(max-width: 850px)").matches) {
      detailsOpen = false;
      renderInspector();
    }
    mentions.address(member.dataset.addressMember);
    return;
  }
  if (e.target.closest("[data-hide-details]")) {
    detailsOpen = false;
    renderInspector();
    $("details").focus();
  }
  if (e.target.closest("[data-edit]"))
    currentRoom() ? openRoom(currentRoom()) : openBot(currentBot());
  if (e.target.closest("[data-memories]")) await openMemories();
  if (e.target.closest("[data-folder]"))
    await bridge("OpenWorkDir", currentBot().id);
  if (e.target.closest("[data-new-thread]")) openThread();
});
$("messages").onclick = run(async (e) => {
  const file = e.target.closest("[data-save-file]");
  if (file) {
    const id = file.closest("[data-id]")?.dataset.id;
    const a = state.conversation?.messages.find(m => m.id === id)?.attachments?.[Number(file.dataset.saveFile)];
    if (a && await bridge("SaveAttachment", a)) notify("文件已保存");
    return;
  }
  const jump = e.target.closest("[data-jump-message]");
  if (jump) {
    const row = [...$("messages").children].find((el) => el.dataset.id === jump.dataset.jumpMessage);
    row?.scrollIntoView({ block: "center" });
    row?.classList.add("highlight");
    return;
  }
  const reply = e.target.closest("[data-reply-message]");
  if (reply && !state.conversation?.closed) {
    const m = state.conversation?.messages.find((m) => m.id === reply.dataset.replyMessage);
    if (m) {
      replyDrafts.set(conversationKey, { id: m.id, author: messageAuthor(m), text: messageExcerpt(m) });
      renderComposer();
      $("draft").focus();
    }
    return;
  }
  const speak = e.target.closest("[data-speak-message]");
  if (speak) {
    const message = state.conversation?.messages.find((m) => m.id === speak.dataset.speakMessage);
    if (message) await voiceUI.speak(message.text);
    return;
  }
  const link = e.target.closest("a");
  if (link) {
    e.preventDefault();
    await bridge("OpenLink", link.getAttribute("href"));
    return;
  }
  const copy = e.target.closest("[data-copy-message]"),
    code = e.target.closest("[data-copy-code]");
  if (copy) {
    const m = state.conversation.messages.find(
      (m) => m.id === copy.dataset.copyMessage,
    );
    await bridge("Copy", m.text);
    notify("消息已复制");
  }
  if (code) {
    await bridge(
      "Copy",
      code.closest(".code-block").querySelector(":scope > pre > code, :scope > .html-source > pre > code").textContent,
    );
    notify("代码已复制");
  }
});
$("cancel-reply").onclick = () => {
  replyDrafts.delete(conversationKey);
  renderComposer();
  $("draft").focus();
};
$("approvals").oninput = (e) => {
  if (!e.target.matches("[data-answer]")) return;
  for (const choice of e.target.closest("[data-approval]").querySelectorAll("[data-answer-choice]"))
    choice.setAttribute("aria-pressed", String(choice.dataset.answerChoice === e.target.value));
};
$("approvals").onclick = run(async (e) => {
  const open = e.target.closest("[data-open-takeover]");
  if (open) {
    const {bot, approval} = open.closest("[data-approval]").dataset;
    open.disabled = true;
    try {
      await computerUI.openTakeover(bot, approval, () => mutate({kind:"approve", bot_id:bot, id:approval, decision:{outcome:"answer", answer:"done"}}));
    } finally { open.disabled = false; }
    return;
  }
  const choice = e.target.closest("[data-answer-choice]");
  if (choice) {
    const input = choice.closest("[data-approval]").querySelector("[data-answer]");
    input.value = choice.dataset.answerChoice;
    input.dispatchEvent(new Event("input", { bubbles: true }));
    input.focus();
    return;
  }
  const button = e.target.closest("[data-decision]");
  if (!button) return;
  const card = button.closest("[data-approval]"),
    answer = button.dataset.decision === "answer" ? card.querySelector("input").value : "";
  if (button.dataset.decision === "answer" && !answer.trim())
    throw new Error("请先填写回答");
  button.disabled = true;
  try {
    await mutate({
      kind: "approve",
      id: card.dataset.approval,
      bot_id: card.dataset.bot,
      decision: { outcome: button.dataset.decision, answer },
    });
  } finally {
    button.disabled = false;
  }
});
messageScroll.addEventListener("scroll", updateJumpButton, { passive: true });
if (client) {
  $("draft").addEventListener("focus", () => {
    if (compactComposer.matches) bottom();
  });
  let previousHeight = messageScroll.clientHeight;
  new ResizeObserver(() => {
    const height = messageScroll.clientHeight;
    // The keyboard and multiline composer reduce the visible list height.
    // Check the old bottom edge before the resize is mistaken for a scroll up.
    if (compactComposer.matches && height > 0 && height < previousHeight && nearBottom(previousHeight)) {
      bottom();
    }
    previousHeight = height;
  }).observe(messageScroll);
}
jumpButton.onclick = bottom;
jumpButton.addEventListener("blur", () => {
  if (client && compactComposer.matches) hideJumpButton();
});
let theme;
try {
  theme = localStorage.getItem("bqbot-theme");
} catch {}
const media = matchMedia("(prefers-color-scheme: dark)");
function applyTheme() {
  const dark = theme ? theme === "dark" : media.matches;
  document.documentElement.dataset.theme = dark ? "dark" : "light";
  $("theme").innerHTML = icon(dark ? "moon" : "sun");
  $("theme").title = dark ? "切换为浅色" : "切换为深色";
}
$("theme").onclick = () => {
  theme = document.documentElement.dataset.theme === "dark" ? "light" : "dark";
  try {
    localStorage.setItem("bqbot-theme", theme);
  } catch {}
  applyTheme();
};
media.addEventListener("change", applyTheme);
applyTheme();
document.addEventListener("keydown", (e) => {
  if (client) return;
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
    e.preventDefault();
    openSearch();
  }
  if (
    (e.metaKey || e.ctrlKey) &&
    e.key.toLowerCase() === "n" &&
    !$("dialog").open
  ) {
    e.preventDefault();
    if (e.shiftKey) openRoom();
    else openThread();
  }
});
// Load recovery state after registering the invalidation listener. Refreshes
// are coalesced and serialized so a late response cannot replace newer state.
if (window.mygo) window.mygo.on("desktop:changed", scheduleRefresh);
(client ? client.then(module => module.startClient(refresh)) : refresh()).catch((err) => {
  render();
  $("status").hidden = false;
  $("status").textContent = err.message;
});
