// Browser and Capacitor clients share the same paired workspace API and conversation UI.
const native = !!window.Capacitor?.isNativePlatform?.();
const $ = (id) => document.getElementById(id);
const empty = () => ({ bots: [], rooms: [], engines: [], threads: {}, unread: {}, conversation: null });
let endpoint = native ? localStorage.getItem("bqbot-server") || "" : location.origin;
let deviceToken = "",
  selected = null,
  directory = null;
let lastView = null;
let authenticated = false,
  generation = 0,
  directoryAt = 0;

function pairScreen(message = "") {
  authenticated = false;
  selected = directory = null;
  deviceToken = "";
  lastView = null;
  generation++;
  $("client-error").textContent = message;
  $("client-server-field").hidden = !native;
  $("client-server").required = native;
  $("client-server").value = native ? endpoint : "";
  $("client-pair").hidden = false;
  document.querySelector(".workspace").hidden = true;
}
function connected() {
  authenticated = true;
  $("client-code").value = "";
  $("client-pair").hidden = true;
  document.querySelector(".workspace").hidden = false;
}
async function request(path, body) {
  const headers = {};
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const conversation = path.startsWith("/api/conversation?");
  const previous = conversation && lastView?.path === path ? lastView : null;
  if (previous?.etag) headers["If-None-Match"] = previous.etag;
  const method = body === undefined ? "GET" : "POST";
  let status, data, etag;
  if (native) {
    headers.Origin = endpoint;
    if (deviceToken) headers.Authorization = "Bearer " + deviceToken;
    const result = await window.Capacitor.Plugins.CapacitorHttp.request({
      url: endpoint + path,
      method,
      headers,
      data: body,
      responseType: "json",
      disableRedirects: true,
      connectTimeout: 10000,
      readTimeout: 45000,
    });
    status = result.status;
    data = result.data;
    etag = new Headers(result.headers).get("etag");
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
  if (status === 401 && authenticated) {
    location.reload();
    throw Error("配对已失效，请重新连接。");
  }
  if (status < 200 || status >= 300)
    throw Error(status === 401 ? "配对码无效或已过期。" : data?.error || "连接失败，请检查服务地址。");
  if (conversation) lastView = { path, etag, data };
  return data;
}
function target(scope, id) {
  if (scope === "room") return { scope, id, bot: "" };
  const bot = directory?.bots.find(
    (b) => b.id === id || directory.threads[b.id]?.some((t) => t.id === id),
  );
  if (!bot) throw Error("当前会话已不可用");
  return { scope: "thread", id, bot: bot.id };
}
async function state() {
  if (!authenticated) return empty();
  const version = generation;
  if (!directory || Date.now() - directoryAt > 15000) {
    const current = await request("/api/directory");
    if (version !== generation) return state();
    directory = current;
    directoryAt = Date.now();
    if (selected) {
      const exists =
        selected.scope === "room"
          ? directory.rooms.some((r) => r.id === selected.id)
          : directory.bots.some((b) => b.id === selected.id) ||
            directory.threads[selected.bot]?.some((t) => t.id === selected.id);
      if (!exists) selected = null;
    }
  }
  if (!selected) {
    if (directory.bots.length) selected = target("thread", directory.bots[0].id);
    else if (directory.rooms.length) selected = target("room", directory.rooms[0].id);
  }
  const choice = selected;
  const c = choice ? await request("/api/conversation?" + new URLSearchParams(choice)) : null;
  if (version !== generation) return state();
  if (c) {
    c.closed = !!directory.threads[choice.bot]?.find((t) => t.id === choice.id)?.closed;
    c.messages ||= [];
    c.approvals = [];
    c.pending ||= [];
  }
  document.documentElement.toggleAttribute("data-providers", directory.providers);
  document.documentElement.toggleAttribute("data-threads", directory.can_create);
  document.documentElement.toggleAttribute("data-workspace", !!directory.workspace);
  return { ...empty(), ...directory, selected: choice?.bot || "", conversation: c };
}
async function action(v) {
  switch (v.kind) {
    case "select":
      selected = target(v.scope, v.id);
      generation++;
      document.documentElement.removeAttribute("data-nav-open");
      return;
    case "send": {
      const to = target(v.scope, v.id);
      return request("/api/messages?" + new URLSearchParams(to), {
        text: v.text,
        attachments: v.attachments,
        reply_to: v.reply_to,
        mode: v.mode,
      });
    }
    case "stop":
      return request("/api/stop?" + new URLSearchParams(target(v.scope, v.id)), {});
    case "save-room": {
      const { name, members, lead_id, reply_mode, instructions } = v.room;
      const room = await request("/api/rooms", {
        name: name.trim() || members.map(id => directory.bots.find(bot => bot.id === id)?.name || id).join("、"),
        members, lead_id, reply_mode, instructions,
      });
      directoryAt = 0;
      selected = target("room", room.id);
      document.documentElement.removeAttribute("data-nav-open");
      generation++;
      return room;
    }
    case "create-thread": {
      const bot = v.bot_id || v.id || selected?.bot;
      const thread = await request("/api/threads", { bot, title: v.text });
      directoryAt = 0;
      selected = { scope: "thread", id: thread.id, bot };
      generation++;
      return thread;
    }
    case "providers":
      return request("/api/providers");
    case "update-provider":
      return request("/api/providers", v.provider);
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
          crypto.randomUUID() +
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
  document.documentElement.dataset.client = native ? "mobile" : "web";
  pairScreen();
  configureKeyboardAccessory();
  $("client-nav").onclick = () => document.documentElement.toggleAttribute("data-nav-open");
  $("client-shade").onclick = () => document.documentElement.removeAttribute("data-nav-open");
  $("client-logout").onclick = async () => {
    try {
      await request("/logout", {});
      location.reload();
    } catch (e) {
      $("status").hidden = false;
      $("status").textContent = e.message;
    }
  };
  $("client-form").onsubmit = async (e) => {
    e.preventDefault();
    const submit = e.target.querySelector("button");
    submit.disabled = true;
    try {
      if (native) {
        const u = new URL($("client-server").value.trim());
        if (
          u.protocol !== "https:" ||
          u.username ||
          u.password ||
          u.pathname !== "/" ||
          u.search ||
          u.hash
        )
          throw Error("请输入完整的 HTTPS 服务地址，例如 https://chat.example.com");
        endpoint = u.origin;
      }
      const result = await request("/pair", { code: $("client-code").value.trim(), native });
      deviceToken = result.device_token || "";
      if (native) localStorage.setItem("bqbot-server", endpoint);
      connected();
      await refresh();
    } catch (e) {
      $("client-error").textContent = e.message;
    } finally {
      submit.disabled = false;
    }
  };
  // Browser and native network stacks can restore their own HttpOnly device cookies.
  if (endpoint) {
    try {
      directory = await request("/api/directory");
      directoryAt = Date.now();
      connected();
    } catch {
      /* The pairing form stays available on a fresh device. */
    }
  }
  await refresh();
  setInterval(() => {
    if (authenticated && !document.hidden)
      refresh().catch((e) => {
        $("status").hidden = false;
        $("status").textContent = e.message;
      });
  }, 1500);
}
