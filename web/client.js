// Browser and Capacitor clients share the same paired workspace API and conversation UI.
import { canNativeStream, httpsOrigin, loadPairedHost, nativeRequest, openNativeStream, pairingCandidate, parsePairingOffer, savePairedHost, withMobileRoute } from "./pairing.js";

const native = !!window.Capacitor?.isNativePlatform?.();
const $ = (id) => document.getElementById(id);
const empty = () => ({ bots: [], rooms: [], engines: [], unread: {}, conversation: null });
let host = { origin: native ? "" : location.origin, trust: "system", token: "" };
let selected = null, directory = null;
let lastView = null, historyPage = null;
const IDLE_POLL_MS = 1500;
const ACTIVE_POLL_MS = 180;
const STREAM_RENDER_MS = 50;
const STREAM_READ_TIMEOUT_MS = 35000;
const STREAM_BACKOFF_MIN_MS = 500;
const STREAM_BACKOFF_MAX_MS = 5000;
let authenticated = false,
  prioritizeConversation = false,
  generation = 0,
  directoryAt = 0,
  pollTimer = null,
  polling = false,
  streamActive = false,
  pollTick = null,
  refreshUI = null,
  streamSupportedOnServer = true,
  activeStream = null,
  liveConversation = null,
  liveChoice = null,
  streamError = "",
  streamRenderTimer = null,
  streamReconnectTimer = null,
  streamBackoffMs = STREAM_BACKOFF_MIN_MS;

function canUseStream() {
  if (!streamSupportedOnServer) return false;
  if (native) return canNativeStream(window.Capacitor?.Plugins) && !!host.token;
  return typeof fetch === "function" && typeof ReadableStream !== "undefined"
    && typeof TextDecoder !== "undefined" && typeof AbortController !== "undefined";
}
function canFastPoll() {
  return !canUseStream() && authenticated && streamActive && !!pollTick && typeof document !== "undefined" && !document.hidden;
}
function stopFastPoll() {
  if (pollTimer !== null) {
    clearTimeout(pollTimer);
    pollTimer = null;
  }
}
function clearStreamTimers() {
  if (streamRenderTimer !== null) {
    clearTimeout(streamRenderTimer);
    streamRenderTimer = null;
  }
  if (streamReconnectTimer !== null) {
    clearTimeout(streamReconnectTimer);
    streamReconnectTimer = null;
  }
}
function stopStream({ clearLive = false } = {}) {
  clearStreamTimers();
  if (activeStream) {
    const current = activeStream;
    activeStream = null;
    current.resolveFirst(null);
    current.handle?.close?.();
  }
  if (clearLive) {
    liveConversation = null;
    liveChoice = null;
    streamError = "";
  }
}
function showClientStatus(message) {
  if (typeof document === "undefined") return;
  const el = $("status");
  if (!el) return;
  el.hidden = !message;
  el.textContent = message || "";
}
function triggerRefresh() {
  if (!refreshUI || !authenticated || typeof document === "undefined" || document.hidden) return;
  refreshUI().catch((e) => {
    showClientStatus(e.message);
  });
}
function scheduleStreamRender(immediate = false) {
  if (!refreshUI || !authenticated || typeof document === "undefined" || document.hidden) return;
  if (immediate) {
    if (streamRenderTimer !== null) {
      clearTimeout(streamRenderTimer);
      streamRenderTimer = null;
    }
    triggerRefresh();
    return;
  }
  if (streamRenderTimer !== null) return;
  streamRenderTimer = setTimeout(() => {
    streamRenderTimer = null;
    triggerRefresh();
  }, STREAM_RENDER_MS);
}
function scheduleStreamReconnect() {
  if (streamReconnectTimer !== null || !authenticated || !selected || !canUseStream()) return;
  if (typeof document === "undefined" || document.hidden) return;
  const delay = streamBackoffMs;
  streamBackoffMs = Math.min(STREAM_BACKOFF_MAX_MS, streamBackoffMs * 2);
  streamReconnectTimer = setTimeout(() => {
    streamReconnectTimer = null;
    if (!authenticated || !selected || !canUseStream() || typeof document === "undefined" || document.hidden) return;
    openConversationStream(selected, generation);
  }, delay);
}
function openBrowserStream(path, handlers) {
  const controller = new AbortController();
  let closed = false;
  let closedByUser = false;
  let timedOut = false;
  let readTimer = null;
  const clearTimer = () => {
    if (readTimer !== null) {
      clearTimeout(readTimer);
      readTimer = null;
    }
  };
  const resetTimer = () => {
    clearTimer();
    readTimer = setTimeout(() => {
      timedOut = true;
      controller.abort();
    }, STREAM_READ_TIMEOUT_MS);
  };
  const finish = (error = "") => {
    clearTimer();
    if (closed) return;
    closed = true;
    handlers.onClose?.(error, "");
  };
  const close = () => {
    closedByUser = true;
    clearTimer();
    controller.abort();
  };
  (async () => {
    try {
      resetTimer();
      const res = await fetch(path, {
        method: "GET",
        headers: { Accept: "text/event-stream" },
        credentials: "same-origin",
        redirect: "error",
        signal: controller.signal,
      });
      if (closedByUser) {
        await res.body?.cancel?.().catch(() => {});
        finish("");
        return;
      }
      handlers.onOpen?.(res.status);
      const contentType = (res.headers.get("content-type") || "").split(";")[0].trim().toLowerCase();
      if (res.status !== 200 || contentType !== "text/event-stream" || !res.body?.getReader) {
        await res.body?.cancel?.().catch(() => {});
        finish(res.status === 200 ? "无效的事件流响应" : "");
        return;
      }
      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      let buffer = "";
      let eventName = "";
      let dataLines = [];
      const dispatch = () => {
        if (dataLines.length > 0 && !closedByUser) {
          const kind = eventName;
          const payload = dataLines.join("\n");
          eventName = "";
          dataLines = [];
          handlers.onEvent?.(kind, payload);
        } else {
          eventName = "";
          dataLines = [];
        }
      };
      const consumeLine = (rawLine) => {
        const line = rawLine.endsWith("\r") ? rawLine.slice(0, -1) : rawLine;
        if (line === "") {
          dispatch();
          return;
        }
        if (line.startsWith(":")) return;
        const colon = line.indexOf(":");
        const field = colon >= 0 ? line.slice(0, colon) : line;
        let value = colon >= 0 ? line.slice(colon + 1) : "";
        if (value.startsWith(" ")) value = value.slice(1);
        if (field === "event") eventName = value;
        else if (field === "data") dataLines.push(value);
      };
      while (true) {
        resetTimer();
        const { value, done } = await reader.read();
        if (done) break;
        buffer += decoder.decode(value, { stream: true });
        let nl;
        while ((nl = buffer.indexOf("\n")) >= 0) {
          consumeLine(buffer.slice(0, nl));
          buffer = buffer.slice(nl + 1);
        }
      }
      if (closedByUser) finish("");
      else finish("事件流已断开");
    } catch (error) {
      if (closedByUser) finish("");
      else if (timedOut) finish("连接超时");
      else finish(error?.message || "连接已断开");
    }
  })();
  return { close };
}
function mergeHistory(choice, c) {
  if (!c) return null;
  const tail = c.messages || [];
  const previous = historyPage;
  const join = previous?.choice === choice && previous.expanded && tail.length
    ? previous.rows.findIndex(m => m.id === tail[0].id) : -1;
  // Keep older pages locally. Each snapshot transfers only the live tail.
  historyPage = join >= 0
    ? { ...previous, rows: previous.rows.slice(0, join).concat(tail) }
    : { choice, rows: tail, before: c.older_before, expanded: false };
  return { ...c, messages: historyPage.rows, older_before: historyPage.before, approvals: [], pending: c.pending || [] };
}
function applyStreamUpdate(choice, u) {
  if (!liveConversation || liveChoice !== choice) return false;
  const rows = (historyPage?.choice === choice ? historyPage.rows : (liveConversation.messages || [])).slice();
  let pending = (liveConversation.pending || []).slice();
  const active = new Set(liveConversation.active_replies || []);

  if (u.queued_user && !pending.some((m) => m.id === u.queued_user.id)) {
    pending.push(u.queued_user);
  }
  if (u.user) {
    pending = pending.filter((m) => m.id !== u.user.id);
    const idx = rows.findIndex((m) => m.id === u.user.id);
    if (idx >= 0) rows[idx] = u.user;
    else rows.push(u.user);
  }
  if (u.queued === 0) pending = [];

  if (u.reply) {
    const idx = rows.findIndex((m) => m.id === u.reply.id);
    if (idx >= 0) rows[idx] = u.reply;
    else rows.push(u.reply);
    if (u.reply.id) active.add(u.reply.id);
  } else if (u.reply_id && u.reply_delta) {
    const idx = rows.findIndex((m) => m.id === u.reply_id);
    if (idx < 0) return false;
    rows[idx] = { ...rows[idx], text: (rows[idx].text || "") + u.reply_delta };
    active.add(u.reply_id);
  }

  if (historyPage?.choice === choice) {
    historyPage = { ...historyPage, rows };
  }
  const busy = !!u.busy;
  liveConversation = {
    ...liveConversation,
    messages: rows,
    pending,
    busy,
    running: u.running ?? liveConversation.running ?? 0,
    queued: u.queued ?? liveConversation.queued ?? 0,
    active_replies: busy ? [...active] : [],
    active_members: busy && Array.isArray(u.active_members) ? u.active_members : [],
    answering: busy ? (u.answering || "") : "",
    phase: busy ? (u.phase || liveConversation.phase || "") : "",
    active_since: busy ? (u.active_since || liveConversation.active_since || "") : "",
    elapsed_ms: busy
      ? (typeof u.elapsed_ms === "number" ? u.elapsed_ms : liveConversation.elapsed_ms)
      : undefined,
  };
  if (u.error) {
    streamError = u.error;
    showClientStatus(streamError);
  }
  return true;
}
function openConversationStream(choice, version) {
  if (!authenticated || !choice || !canUseStream() || typeof document === "undefined" || document.hidden) return null;
  const key = `${choice.scope}:${choice.id}:${choice.bot}:${version}`;
  if (activeStream && activeStream.key === key) return activeStream;
  stopStream();
  const path = "/api/conversation/events?" + new URLSearchParams(choice);
  let resolveFirstRaw;
  const firstSnapshot = new Promise((resolve) => {
    resolveFirstRaw = resolve;
  });
  let firstSettled = false;
  const resolveFirst = (value) => {
    if (!firstSettled) {
      firstSettled = true;
      resolveFirstRaw(value);
    }
  };
  const streamObj = {
    key,
    version,
    choice,
    ready: false,
    awaited: false,
    status: 0,
    handle: null,
    firstSnapshot,
    resolveFirst,
  };
  activeStream = streamObj;
  const handlers = {
    onOpen(status) {
      if (activeStream !== streamObj || version !== generation) return;
      streamObj.status = status;
      if (status === 401) {
        stopStream({ clearLive: true });
        pairScreen("配对已失效，请重新连接。");
        return;
      }
      if (status === 404 || status === 501) {
        streamSupportedOnServer = false;
        stopStream({ clearLive: true });
        if (!streamObj.awaited) triggerRefresh();
      }
    },
    onEvent(eventName, rawData) {
      if (activeStream !== streamObj || version !== generation) return;
      let data;
      try {
        data = JSON.parse(rawData);
      } catch {
        return;
      }
      if (eventName === "snapshot") {
        const wasReady = streamObj.ready;
        streamObj.ready = true;
        streamBackoffMs = STREAM_BACKOFF_MIN_MS;
        streamError = data?.error || "";
        liveChoice = choice;
        liveConversation = mergeHistory(choice, data);
        showClientStatus(streamError);
        resolveFirst(liveConversation);
        if (wasReady || !streamObj.awaited) scheduleStreamRender(true);
      } else if (eventName === "update") {
        if (!applyStreamUpdate(choice, data)) {
          stopStream();
          scheduleStreamReconnect();
          return;
        }
        scheduleStreamRender(false);
      } else if (eventName === "directory") {
        directory = data;
        directoryAt = Date.now();
        const exists =
          choice.scope === "room"
            ? directory.rooms.some((r) => r.id === choice.id)
            : directory.bots.some((b) => b.id === choice.id);
        if (!exists) {
          selected = null;
          stopStream({ clearLive: true });
          triggerRefresh();
        } else {
          scheduleStreamRender(true);
        }
      }
    },
    onClose(errorMsg, code) {
      if (activeStream !== streamObj) return;
      activeStream = null;
      resolveFirst(null);
      if (code === "PIN_VALIDATION") {
        stopStream({ clearLive: true });
        pairScreen(errorMsg || "无法验证主机证书或公钥，请核对电脑后重新扫码。");
        return;
      }
      if (!authenticated || version !== generation || typeof document === "undefined" || document.hidden) return;
      if (streamObj.status === 401) return;
      if (streamObj.status === 404 || streamObj.status === 501) {
        if (!streamObj.awaited) triggerRefresh();
        return;
      }
      if (streamObj.status === 403) {
        directoryAt = 0;
        selected = null;
        liveConversation = null;
        liveChoice = null;
        triggerRefresh();
        return;
      }
      const statusMessage =
        !errorMsg && streamObj.status && streamObj.status !== 200
          ? streamObj.status === 429
            ? "当前设备连接数已达上限，请关闭多余标签页后重试。"
            : `连接异常（HTTP ${streamObj.status}），正在重试…`
          : errorMsg;
      if (statusMessage) {
        streamError = statusMessage;
        showClientStatus(statusMessage);
      }
      scheduleStreamReconnect();
    },
  };
  try {
    const handle = native
      ? openNativeStream(window.Capacitor.Plugins, host, path, handlers)
      : openBrowserStream(path, handlers);
    if (activeStream !== streamObj) {
      handle?.close?.();
      return null;
    }
    streamObj.handle = handle;
  } catch (error) {
    activeStream = null;
    resolveFirst(null);
    if (error.code === "PIN_VALIDATION" && authenticated) {
      stopStream({ clearLive: true });
      pairScreen(error.message);
    } else {
      streamError = error.message;
      showClientStatus(error.message);
      scheduleStreamReconnect();
    }
    return null;
  }
  return streamObj;
}
async function runPollTick() {
  if (!pollTick || polling || typeof document === "undefined" || document.hidden) return;
  polling = true;
  try {
    await pollTick();
  } finally {
    polling = false;
    if (canFastPoll()) scheduleFastPoll();
    else stopFastPoll();
  }
}
function scheduleFastPoll() {
  if (pollTimer !== null || polling || !canFastPoll()) return;
  pollTimer = setTimeout(async () => {
    pollTimer = null;
    if (polling || !canFastPoll()) return;
    await runPollTick();
  }, ACTIVE_POLL_MS);
}
function setStreamActive(active) {
  streamActive = !!active;
  if (streamActive) scheduleFastPoll();
  else stopFastPoll();
}

function showClientScreen(screen) {
  $("client-pair").hidden = screen !== "pair";
  $("client-connecting").hidden = screen !== "connecting";
  document.querySelector(".workspace").hidden = screen !== "workspace";
}
function pairScreen(message = "") {
  authenticated = false;
  prioritizeConversation = false;
  stopStream({ clearLive: true });
  setStreamActive(false);
  stopFastPoll();
  selected = directory = null;
  lastView = historyPage = null;
  generation++;
  $("client-error").textContent = message;
  $("client-code").value = "";
  $("client-server").disabled = !native;
  $("client-server").value = native ? host.origin : "";
  $("client-server-field").hidden = !native;
  $("client-manual").hidden = native;
  $("client-manual-toggle").hidden = !native;
  $("client-manual-toggle").setAttribute("aria-expanded", "false");
  $("client-scan").hidden = !native;
  showClientScreen("pair");
}
function connected() {
  authenticated = true;
  $("client-code").value = "";
  showClientScreen("workspace");
}
async function request(path, body, peer = host) {
  const version = generation;
  const headers = {};
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const conversation = path.startsWith("/api/conversation?") && !new URLSearchParams(path.split("?")[1]).has("before");
  const previous = conversation && lastView?.path === path ? lastView : null;
  if (previous?.etag) headers["If-None-Match"] = previous.etag;
  const method = body === undefined ? "GET" : "POST";
  let status, data, etag;
  if (native) {
    try {
      ({ status, data, etag } = await nativeRequest(window.Capacitor.Plugins, peer, path, body, previous?.etag));
    } catch (error) {
      if (error.code === "PIN_VALIDATION" && authenticated && peer === host) pairScreen(error.message);
      throw error;
    }
  } else {
    const res = await fetch(path, {
      method,
      headers,
      credentials: "same-origin",
      redirect: "error",
      body: JSON.stringify(body),
    });
    status = res.status;
    etag = res.headers.get("etag");
    if (status !== 304) data = await res.json();
  }
  if (status === 304 && previous) return previous.data;
  if (status === 401 && authenticated && peer === host) {
    pairScreen("配对已失效，请重新连接。");
    throw Error("配对已失效，请重新连接。");
  }
  if (status < 200 || status >= 300) {
    const error = Error(status === 401 ? "配对码无效或已过期。" : data?.error || "连接失败，请检查服务地址。");
    error.status = status;
    throw error;
  }
  if (conversation && peer === host && version === generation) lastView = { path, etag, data };
  return data;
}
function target(scope, id) {
  if (scope === "room") return { scope, id, bot: "" };
  const bot = directory?.bots.find((b) => b.id === id);
  if (!bot) throw Error("当前会话已不可用");
  return { scope: "thread", id, bot: bot.id };
}
async function state() {
  if (!authenticated) return empty();
  const version = generation;
  // On a tap, load the known chat first. The next poll still refreshes a stale
  // directory, and explicit invalidations after edits always take priority.
  const deferDirectory = prioritizeConversation && directoryAt !== 0;
  prioritizeConversation = false;
  const streamLive = canUseStream() && activeStream?.ready && liveChoice === selected && !!liveConversation;
  const needDirectory = !directory || directoryAt === 0 || (!streamLive && !deferDirectory && Date.now() - directoryAt > 15000);
  if (needDirectory) {
    const current = await request("/api/directory");
    if (version !== generation) return null;
    directory = current;
    directoryAt = Date.now();
    if (selected) {
      const exists =
        selected.scope === "room"
          ? directory.rooms.some((r) => r.id === selected.id)
          : directory.bots.some((b) => b.id === selected.id);
      if (!exists) {
        selected = null;
        stopStream({ clearLive: true });
      }
    }
  }
  if (!selected) {
    if (directory.bots.length) selected = target("thread", directory.bots[0].id);
    else if (directory.rooms.length) selected = target("room", directory.rooms[0].id);
  }
  const choice = selected;
  let c = null;
  if (choice) {
    if (canUseStream() && typeof document !== "undefined" && !document.hidden) {
      const stream = openConversationStream(choice, version);
      if (liveChoice === choice && liveConversation) {
        c = liveConversation;
      } else if (stream) {
        stream.awaited = true;
        const snap = await stream.firstSnapshot;
        if (version !== generation) return null;
        if (snap) {
          c = snap;
        } else if (!canUseStream()) {
          const fetched = await request("/api/conversation?" + new URLSearchParams(choice));
          if (version !== generation) return null;
          setStreamActive(fetched?.busy || fetched?.active_replies?.length > 0);
          c = mergeHistory(choice, fetched);
        } else {
          return null;
        }
      }
    } else {
      const fetched = await request("/api/conversation?" + new URLSearchParams(choice));
      if (version !== generation) return null;
      setStreamActive(fetched?.busy || fetched?.active_replies?.length > 0);
      c = mergeHistory(choice, fetched);
    }
  }
  document.documentElement.toggleAttribute("data-providers", directory.providers);
  document.documentElement.toggleAttribute("data-workspace", !!directory.workspace);
  return { ...empty(), ...directory, selected: choice?.bot || "", conversation: c, status: streamError };
}
async function action(v) {
  switch (v.kind) {
    case "select":
      selected = target(v.scope, v.id);
      prioritizeConversation = true;
      stopStream({ clearLive: true });
      setStreamActive(false);
      generation++;
      document.documentElement.removeAttribute("data-nav-open");
      return {
        id: selected.scope === "room" ? "room:" + selected.id : selected.id,
        room_id: selected.scope === "room" ? selected.id : "",
        bot_id: selected.bot, loading: true, messages: [], pending: [],
      };
    case "older-messages": {
      const page = historyPage;
      if (!page?.before || page.choice !== selected) return;
      const data = await request("/api/conversation?" + new URLSearchParams({...selected, before: page.before}));
      if (page.choice === selected) {
        historyPage = {choice: selected, rows: (data.messages || []).concat(page.rows), before: data.older_before, expanded: true};
        if (liveChoice === selected && liveConversation) {
          liveConversation = { ...liveConversation, messages: historyPage.rows, older_before: historyPage.before };
        }
      }
      return;
    }
    case "send": {
      const version = generation;
      const to = target(v.scope, v.id);
      const res = await request("/api/messages?" + new URLSearchParams(to), {
        text: v.text,
        attachments: v.attachments,
        reply_to: v.reply_to,
        mode: v.mode,
      });
      if (version === generation && authenticated) {
        if (canUseStream()) {
          const alreadyObserved = !!res?.id && (
            liveConversation?.messages?.some((m) => m.id === res.id) ||
            liveConversation?.pending?.some((m) => m.id === res.id)
          );
          if (res?.id && !alreadyObserved && liveConversation && liveChoice?.scope === to.scope && liveChoice?.id === to.id && !liveConversation.busy) {
            liveConversation = {
              ...liveConversation,
              busy: true,
              running: Math.max(1, liveConversation.running || 0),
              phase: liveConversation.phase || "working",
            };
          }
          if (!activeStream && selected) {
            streamBackoffMs = STREAM_BACKOFF_MIN_MS;
            openConversationStream(selected, generation);
          }
        } else {
          setStreamActive(true);
        }
      }
      return res;
    }
    case "stop":
      return request("/api/stop?" + new URLSearchParams(target(v.scope, v.id)), {run_id: v.run_id});
    case "save-room": {
      const { name, members, lead_id, reply_mode, instructions } = v.room;
      const room = await request("/api/rooms", {
        name: name.trim() || members.map(id => directory.bots.find(bot => bot.id === id)?.name || id).join("、"),
        members, lead_id, reply_mode, instructions,
      });
      directoryAt = 0;
      selected = target("room", room.id);
      stopStream({ clearLive: true });
      setStreamActive(false);
      document.documentElement.removeAttribute("data-nav-open");
      generation++;
      return room;
    }
    case "save-partner-config":
      await request("/api/partner-config?bot=" + encodeURIComponent(v.id), { revision: v.revision, profile: v.profile });
      directoryAt = 0;
      stopStream();
      generation++;
      return;
    case "providers":
      return request("/api/providers");
    case "phone-control":
      if (!native) throw Error("请使用已配对的手机 App");
      return request("/api/computer-action", {bot_id: v.id, action: v.action, code: v.code});
    case "computer-overview":
      return request("/api/computers");
    case "update-provider":
      return request("/api/providers", v.provider);
    case "dismiss-status":
      streamError = "";
      return;
  }
  throw Error("此操作需要在桌面端完成");
}
function validatePickedFiles(list) {
  if (list.length > 4 || list.some(f => !Number.isSafeInteger(f.size) || f.size < 0 || f.size > 5 * 1024 * 1024)
    || list.reduce((sum, f) => sum + f.size, 0) > 12 * 1024 * 1024)
    throw Error("最多选择四个文件，每个 5 MiB，合计 12 MiB。");
}

function attachment(name, type, data) {
  const mime = ["image/png", "image/jpeg", "image/gif", "image/webp"].includes(type) ? type : "application/octet-stream";
  return { name, mime, data };
}

async function files(source) {
  if (source === "files" || source === "album") {
    const { FilePicker, Filesystem } = window.Capacitor.Plugins;
    let result;
    try {
      result = source === "album"
        ? await FilePicker.pickMedia({ limit: 4, ordered: true, skipTranscoding: false })
        : await FilePicker.pickFiles({ limit: 0 });
    } catch (error) {
      if (error.message === "pickFiles canceled.") return [];
      throw error;
    }
    validatePickedFiles(result.files);
    return Promise.all(result.files.map(async file => {
      const { data } = await Filesystem.readFile({ path: file.path });
      return attachment(file.name, file.mimeType, data);
    }));
  }
  const input = document.createElement("input");
  input.type = "file";
  if (source === "camera") {
    input.accept = "image/*,video/*";
    input.capture = "environment";
  } else {
    input.multiple = true;
  }
  return new Promise((resolve, reject) => {
    input.oncancel = () => resolve([]);
    input.onchange = async () => {
      try {
        const list = Array.from(input.files);
        validatePickedFiles(list);
        resolve(await Promise.all(list.map(file => new Promise((ok, fail) => {
          const reader = new FileReader();
          reader.onload = () => ok(attachment(file.name, file.type, reader.result.split(",")[1]));
          reader.onerror = () => fail(reader.error);
          reader.readAsDataURL(file);
        }))));
      } catch (error) {
        reject(error);
      }
    };
    input.click();
  });
}
export async function clientCall(method, value) {
  switch (method) {
    case "PartnerConfig":
      return request("/api/partner-config?bot=" + encodeURIComponent(value));
    case "State":
      return state();
    case "Action":
      return action(value);
    case "PickAttachments":
      return files(value);
    case "Copy":
      return navigator.clipboard.writeText(value);
    case "OpenLink": {
      const url = new URL(value);
      if (["https:", "http:"].includes(url.protocol))
        window.open(url.href, "_blank", "noopener,noreferrer");
      return;
    }
    case "SaveAttachment": {
      if (native) {
        const name = value.name.replace(/[\\/:]/g, "_");
        const path =
          "bqbot-share/" +
          (crypto.randomUUID?.() ?? Array.from(crypto.getRandomValues(new Uint32Array(4))).join("-")) +
          "/" +
          (name === "." || name === ".." ? "attachment" : name);
        const file = await window.Capacitor.Plugins.Filesystem.writeFile({
          directory: "CACHE",
          path,
          data: value.data,
          recursive: true,
        });
        await window.Capacitor.Plugins.Share.share({ files: [file.uri], title: name });
        return true;
      }
      const bytes = Uint8Array.from(atob(value.data), (c) => c.charCodeAt(0));
      const file = new File([bytes], value.name, { type: value.mime });
      if (navigator.canShare?.({ files: [file] })) {
        await navigator.share({ files: [file] });
        return true;
      }
      const a = document.createElement("a");
      a.download = file.name;
      a.href = URL.createObjectURL(file);
      a.click();
      setTimeout(() => URL.revokeObjectURL(a.href), 60000);
      return true;
    }
  }
  throw Error("此操作需要在桌面端完成");
}
function configureKeyboardAccessory() {
  if (window.Capacitor?.getPlatform?.() !== "ios") return;
  const keyboard = window.Capacitor.Plugins.Keyboard;
  if (!keyboard) return;
  const pair = $("client-pair");
  const dialog = $("dialog");
  // Set the mode before the composer receives focus and iOS builds its keyboard.
  const update = () => keyboard.setAccessoryBarVisible({ isVisible: !pair.hidden || dialog.open })
    .catch((error) => console.warn("设置键盘辅助栏失败", error));
  const observer = new MutationObserver(update);
  observer.observe(pair, { attributes: true, attributeFilter: ["hidden"] });
  observer.observe(dialog, { attributes: true, attributeFilter: ["open"] });
  update();
}

export async function startClient(refresh) {
  refreshUI = refresh;
  document.documentElement.dataset.client = native ? "mobile" : "web";
  let restoreError = "", legacy = false;
  if (native) {
    document.querySelector(".workspace").hidden = true;
    try {
      const saved = await loadPairedHost(window.Capacitor.Plugins);
      if (saved) host = saved;
      else if (localStorage.getItem("bqbot-server")) {
        // Previous builds restored an HttpOnly cookie via CapacitorHttp.
        host.origin = httpsOrigin(localStorage.getItem("bqbot-server"));
        legacy = true;
      }
    } catch {
      restoreError = "无法读取已保存的配对信息。请解锁设备后重试，或重新扫描电脑上的二维码。";
    }
    $("client-pair-help").textContent = "在电脑「设置 → 远程访问」点击「配对手机」，用这台手机扫描二维码。";
    $("client-code-label").textContent = "配对码或复制的配对信息";
    $("client-code").removeAttribute("pattern");
    $("client-code").maxLength = 4096;
    $("client-code").oninput = () => {
      $("client-server-field").hidden = $("client-code").value.trimStart().startsWith("{");
      $("client-server").disabled = $("client-server-field").hidden;
    };
  }
  if (native && (host.token || legacy)) showClientScreen("connecting");
  else pairScreen(restoreError);
  configureKeyboardAccessory();
  $("client-nav").onclick = () => document.documentElement.toggleAttribute("data-nav-open");
  $("client-shade").onclick = () => document.documentElement.removeAttribute("data-nav-open");
  $("client-logout").onclick = async () => {
    try {
      await request("/logout", {});
      authenticated = false;
      stopStream({ clearLive: true });
      setStreamActive(false);
      stopFastPoll();
      if (native && !legacy) await savePairedHost(window.Capacitor.Plugins, { origin: host.origin, trust: host.trust, token: "" });
      location.reload();
    } catch (e) {
      $("status").hidden = false;
      $("status").textContent = e.message;
    }
  };

  const form = $("client-form");
  const submit = form.querySelector('[type="submit"]');
  const scan = $("client-scan"), manual = $("client-manual-toggle");
  const camera = $("client-camera");
  let scanner = null;
  manual.onclick = () => {
    const fields = $("client-manual");
    fields.hidden = !fields.hidden;
    manual.setAttribute("aria-expanded", String(!fields.hidden));
  };

  async function pair(offer) {
    if (restoreError && offer.trust === "system") throw Error(restoreError);
    let candidate = pairingCandidate(offer, host);
    const result = await request("/pair", { code: offer.code, native }, candidate);
    if (native) {
      if (!/^[0-9a-f]{64}$/.test(result?.device_token || "")) throw Error("主机未返回有效设备凭据。");
      candidate.token = result.device_token;
      try {
        candidate = withMobileRoute(candidate, result.tailcat);
        await savePairedHost(window.Capacitor.Plugins, candidate);
      } catch (error) {
        // The code has already been redeemed. Revoke the unsaved session on this host.
        await request("/logout", {}, candidate).catch(() => {});
        throw error;
      }
      localStorage.removeItem("bqbot-server");
      legacy = false;
      restoreError = "";
    }
    host = candidate;
    streamSupportedOnServer = true;
    streamBackoffMs = STREAM_BACKOFF_MIN_MS;
    connected();
    await refresh();
    if (canFastPoll()) scheduleFastPoll();
  }

  async function connect(readOffer) {
    if (submit.disabled) return;
    generation++; // A startup reconnect may still be in flight.
    submit.disabled = scan.disabled = manual.disabled = true;
    $("client-error").textContent = "";
    try {
      const offer = await readOffer();
      if (offer) await pair(offer);
    } catch (error) {
      $("client-error").textContent = error.message;
    } finally {
      submit.disabled = scan.disabled = manual.disabled = false;
    }
  }
  scan.onclick = () => connect(async () => {
    const { scanPairingCode } = await import("./pairing-scanner.js");
    scanner = new AbortController();
    const { signal } = scanner;
    camera.hidden = false;
    scan.hidden = manual.hidden = $("client-manual").hidden = true;
    manual.setAttribute("aria-expanded", "false");
    try {
      const text = await scanPairingCode($("client-camera-preview"), signal);
      return text ? parsePairingOffer(text) : null;
    } catch (error) {
      if (!signal.aborted) throw error;
    } finally {
      scanner = null;
      camera.hidden = true;
      scan.hidden = manual.hidden = false;
    }
  });
  $("client-scan-cancel").onclick = () => scanner?.abort();
  document.addEventListener("visibilitychange", () => { if (document.hidden) scanner?.abort(); });
  window.addEventListener("pagehide", () => {
    scanner?.abort();
    stopFastPoll();
    stopStream();
  });
  window.addEventListener("pageshow", () => {
    if (typeof document === "undefined" || document.hidden) return;
    if (authenticated && canUseStream()) {
      streamBackoffMs = STREAM_BACKOFF_MIN_MS;
      if (selected) openConversationStream(selected, generation);
    } else if (canFastPoll()) {
      scheduleFastPoll();
    }
  });

  form.onsubmit = (event) => {
    event.preventDefault();
    return connect(() => {
      const code = $("client-code").value.trim();
      if (native && code.startsWith("{")) return parsePairingOffer(code);
      if (!/^\d{10}$/.test(code)) throw Error("请输入十位配对码。");
      const origin = native ? httpsOrigin($("client-server").value.trim()) : location.origin;
      return { code, origin, trust: origin === host.origin ? host.trust : "system" };
    });
  };

  let retryAt = 0, restoring = false;
  $("client-change-host").onclick = () => {
    retryAt = 0;
    pairScreen();
  };
  async function restore() {
    const version = generation, peer = host;
    if (retryAt) $("client-connect-status").textContent = "正在重新连接…";
    retryAt = 0;
    restoring = true;
    try {
      const restored = await request("/api/directory", undefined, peer);
      if (version !== generation) return;
      // Older native pairings can obtain a route during their next authenticated LAN visit.
      if (native && peer.token && peer.trust !== "system" && !peer.tailcat) {
        const route = await request("/api/mobile-route", undefined, peer).catch(error => {
          if (error.status === 401 || error.code === "PIN_VALIDATION") throw error;
          return null;
        });
        if (version !== generation) return;
        if (route?.tailcat) {
          const upgraded = withMobileRoute(peer, route.tailcat);
          await savePairedHost(window.Capacitor.Plugins, upgraded);
          if (version !== generation) return;
          host = upgraded;
        }
      }
      if (version === generation) {
        directory = restored;
        directoryAt = Date.now();
        connected();
      }
    } catch (error) {
      if (native && version === generation) {
        if (error.status === 401) pairScreen("配对已失效，请在电脑上重新生成配对码。");
        else if (error.code === "PIN_VALIDATION") pairScreen(error.message);
        else {
          $("client-connect-status").textContent = "暂时无法连接，将自动重试。";
          retryAt = Date.now() + 5000;
        }
      }
    } finally {
      restoring = false;
    }
  }
  pollTick = async () => {
    if (typeof document === "undefined" || document.hidden) return;
    if (authenticated) {
      if (canUseStream()) {
        if (!activeStream && streamReconnectTimer === null && selected) {
          openConversationStream(selected, generation);
          return;
        }
        if (activeStream?.ready && !liveConversation?.busy && Date.now() - directoryAt > 15000) {
          const version = generation;
          try {
            const current = await request("/api/directory");
            if (version !== generation) return;
            directory = current;
            directoryAt = Date.now();
            if (selected) {
              const exists =
                selected.scope === "room"
                  ? directory.rooms.some((r) => r.id === selected.id)
                  : directory.bots.some((b) => b.id === selected.id);
              if (!exists) {
                selected = null;
                stopStream({ clearLive: true });
                await refresh();
                return;
              }
            }
            scheduleStreamRender(true);
          } catch (e) {
            showClientStatus(e.message);
          }
        }
        return;
      }
      try {
        await refresh();
      } catch (e) {
        setStreamActive(false);
        if (typeof document === "undefined") return;
        $("status").hidden = false;
        $("status").textContent = e.message;
      }
    } else if (retryAt && Date.now() >= retryAt && !restoring && !submit.disabled) {
      try {
        await restore();
        if (authenticated && typeof document !== "undefined") await refresh();
      } catch (e) {
        if (typeof document === "undefined") return;
        $("client-error").textContent = e.message;
      }
    }
  };
  document.addEventListener("visibilitychange", () => {
    if (document.hidden) {
      stopFastPoll();
      stopStream();
    } else if (authenticated && canUseStream()) {
      streamBackoffMs = STREAM_BACKOFF_MIN_MS;
      if (selected) openConversationStream(selected, generation);
      else triggerRefresh();
    } else if (canFastPoll()) {
      scheduleFastPoll();
    }
  });
  if (!native || host.token || legacy) await restore();
  if (authenticated) await refresh();
  if (canFastPoll()) scheduleFastPoll();
  setInterval(() => {
    if (typeof document === "undefined" || document.hidden || polling) return;
    if (!canUseStream() && streamActive && pollTimer !== null) return;
    runPollTick();
  }, IDLE_POLL_MS);
}
